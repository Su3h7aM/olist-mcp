package sync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// One job per account and resource owns the active window and its page cursor.
type windowCheckpoint struct {
	List      Checkpoint
	Window    replica.Window
	Ready     bool
	LastClass int
	NextUnit  time.Time
}

func windowProgress(state windowCheckpoint, next time.Time) (jobs.Progress, error) {
	body, err := json.Marshal(state)
	return jobs.Progress{Checkpoint: body, NextRun: next}, err
}

func (s cycle) runWindow(ctx context.Context, work *jobs.Work) (err error) {
	defer func() {
		if err != nil {
			err = &jobCallError{error: err, calls: s.calls}
		}
	}()
	var state windowCheckpoint
	if work.Checkpoint != nil {
		if err := json.Unmarshal(work.Checkpoint, &state); err != nil {
			return stageFailure(stageCheckpoint, telemetry.WrapCause("read window checkpoint", err))
		}
	}
	now := s.now().UTC()
	if state.List.Sweep == 0 {
		return s.startWindow(work, state, now)
	}
	if state.Ready {
		err = s.finishWindow(work, state, now)
	} else {
		err = s.windowPage(ctx, work, state, now)
	}
	if errors.Is(err, replica.ErrWindowUnstable) || errors.Is(err, replica.ErrSweepChanged) {
		return s.retryWindow(work, state, now, errors.Is(err, replica.ErrWindowUnstable))
	}
	// Keep the cursor through ordinary page failures. Yield the window after
	// repeated failures so its neighbours can still run in the list lane.
	if err != nil && !state.Ready && work.Attempts >= 2 && ctx.Err() == nil && !errors.Is(err, jobs.ErrPauseAccount) {
		return s.retryWindow(work, state, now, false)
	}
	return err
}

func (s *cycle) startWindow(work *jobs.Work, state windowCheckpoint, now time.Time) error {
	return work.SaveDynamic(func(ctx context.Context, tx jobs.Tx) (jobs.Progress, error) {
		if now.Before(state.NextUnit) {
			return windowProgress(state, state.NextUnit)
		}
		window, class, err := s.pickWindow(ctx, tx, work.AccountID, now, state.LastClass)
		if err != nil {
			return jobs.Progress{}, err
		}
		if window == nil {
			return windowProgress(state, now.Add(windowPollInterval))
		}
		run, err := replica.ReserveRevision(ctx, tx)
		if err != nil {
			return jobs.Progress{}, err
		}
		state.Window, state.LastClass = *window, class
		state.List = Checkpoint{Stage: StageList, Sweep: run, Started: now, Partition: listPartition{Active: s.spec.PartitionFilter != ""}}
		return windowProgress(state, now)
	})
}

func (s *cycle) windowPage(ctx context.Context, work *jobs.Work, state windowCheckpoint, now time.Time) (failure error) {
	mapping, _, ok := s.spec.WindowMapping(state.Window.DateField)
	if !ok || !state.Window.Valid() {
		return telemetry.NewCause("invalid window checkpoint")
	}
	params := url.Values{
		mapping.StartParameter: {state.Window.Start.Format(time.DateOnly)},
		mapping.EndParameter:   {state.Window.End.AddDate(0, 0, -1).Format(time.DateOnly)},
	}
	offset, partitions, err := s.listParameters(state.List, params)
	if err != nil {
		return err
	}
	params.Set("limit", strconv.Itoa(PageSize))
	params.Set("offset", strconv.FormatInt(offset, 10))
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	var res *olist.Response
	defer func() { failure = observationFailure(failure, s.spec.ListOperation, res, 0, &offset) }()
	res, err = s.read(ctx, work.AccountID, s.spec.ListOperation, nil, params)
	if err != nil {
		return err
	}
	if res.Status != http.StatusOK {
		return errUpstreamStatus
	}
	// A window can only publish a paginated response with a known total, even
	// when the resource's usual decoder also accepts an unpaginated shape.
	page, err := replica.DecodeListPage(res.Body, PageSize, offset)
	if err != nil {
		return errors.Join(replica.ErrWindowUnstable, err)
	}
	partition := state.List.Partition.Index
	state.Ready, err = state.List.advanceList(&page, offset, partitions, false)
	if err != nil {
		return errors.Join(replica.ErrWindowUnstable, err)
	}
	return work.SaveDynamic(func(ctx context.Context, tx jobs.Tx) (jobs.Progress, error) {
		if err := s.spec.StoreWindowPage(ctx, tx, work.AccountID, state.Window, page, state.List.Sweep, revision, partition); err != nil {
			return jobs.Progress{}, err
		}
		return windowProgress(state, now)
	})
}

func (state windowCheckpoint) betweenWindows(now time.Time) windowCheckpoint {
	return windowCheckpoint{LastClass: state.LastClass, NextUnit: now.Add(listStartMargin)}
}

func (s *cycle) finishWindow(work *jobs.Work, state windowCheckpoint, now time.Time) error {
	return work.SaveDynamic(func(ctx context.Context, tx jobs.Tx) (jobs.Progress, error) {
		account := work.AccountID
		next := nextListStart(now, state.List.Started, s.spec.Interval, now.Sub(state.List.Started))
		if err := s.spec.CompleteWindow(ctx, tx, account, state.Window, state.List.Sweep, state.List.Started, now); err != nil {
			return jobs.Progress{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE replica_window_coverage SET next_run_at=$6 WHERE `+replica.WindowKeySQL,
			append(state.Window.Key(account, s.spec.Resource), next)...); err != nil {
			return jobs.Progress{}, err
		}
		kind := DetailJobKind(s.spec.Resource)
		if err := ensureDetailJobTx(ctx, tx, account, kind); err != nil {
			return jobs.Progress{}, err
		}
		if err := wakeDetailJob(ctx, tx, account, kind, now); err != nil {
			return jobs.Progress{}, err
		}
		nextState := state.betweenWindows(now)
		return windowProgress(nextState, nextState.NextUnit)
	})
}

func (s *cycle) retryWindow(work *jobs.Work, state windowCheckpoint, now time.Time, unstable bool) error {
	return work.SaveDynamic(func(ctx context.Context, tx jobs.Tx) (jobs.Progress, error) {
		account := work.AccountID
		if err := s.spec.EnsureWindow(ctx, tx, account, state.Window); err != nil {
			return jobs.Progress{}, err
		}
		if err := replica.ClearWindowRun(ctx, tx, state.List.Sweep); err != nil {
			return jobs.Progress{}, err
		}
		key := state.Window.Key(account, s.spec.Resource)
		var failures int
		err := tx.QueryRow(ctx, `UPDATE replica_window_coverage SET next_run_at=$6,
 unstable_runs=unstable_runs+CASE WHEN $7 THEN 1 ELSE 0 END WHERE `+replica.WindowKeySQL+` RETURNING unstable_runs`,
			append(key, now.Add(s.spec.Interval/2), unstable)...).Scan(&failures)
		if err != nil {
			return jobs.Progress{}, err
		}
		if failures >= 2 && state.Window.End.After(state.Window.Start.AddDate(0, 0, 1)) {
			if err := s.splitWindow(ctx, tx, account, state.Window); err != nil {
				return jobs.Progress{}, err
			}
		}
		nextState := state.betweenWindows(now)
		return windowProgress(nextState, nextState.NextUnit)
	})
}
