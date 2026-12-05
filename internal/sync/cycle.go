// Package sync loads Olist data into the replica with durable jobs.
package sync

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	PageSize     = 100
	fullInterval = 24 * time.Hour
	// The overlap allows for clock and time zone differences around the watermark.
	updateOverlap = 48 * time.Hour

	// The stage words of a failure, for the log line of the worker. They are fixed
	// words, so a log line can hold them.
	stageStart      = "start"
	stageReference  = "reference"
	stageCheckpoint = "checkpoint"
	stageUnknown    = "unknown"
)

// Fetch performs an Olist read on the sync lane. A reauthorization error must
// match jobs.ErrPauseAccount.
type Fetch func(context.Context, string, olist.Request) (*olist.Response, proxy.Report, error)

type cycle struct {
	now      func() time.Time
	pool     *pgxpool.Pool
	fetch    Fetch
	spec     replica.ResourceSpec
	logger   *slog.Logger
	calls    callTotals
	requests requestStreak
}

// runList commits one list page per lease so another account can make
// progress. The list never waits for detail work: details run in the separate
// detail job of the resource.
func (s cycle) runList(ctx context.Context, work *jobs.Work) (err error) {
	var state Checkpoint
	defer func() {
		if err != nil {
			err = &jobCallError{error: err, calls: s.calls}
		} else if s.logger != nil {
			attrs := []slog.Attr{slog.String("kind", work.Kind), slog.String("resource", s.spec.Name),
				slog.String("account_id", work.AccountID), slog.String("stage", stageWord(state.Stage)), slog.Int("attempt", work.Attempts+1)}
			s.logger.LogAttrs(ctx, slog.LevelInfo, "replica sync job completed", append(attrs, s.calls.fields()...)...)
		}
	}()
	if work.Checkpoint != nil {
		if err := json.Unmarshal(work.Checkpoint, &state); err != nil {
			return stageFailure(stageCheckpoint, telemetry.WrapCause("read sync checkpoint", err))
		}
	}
	now := s.now().UTC()
	switch state.Stage {
	case "":
		err = s.start(ctx, work, state, now)
	case StageList:
		switch {
		case state.Confirm != nil:
			err = s.confirmSweepMisses(ctx, work, &state, now)
		case s.spec.PartitionFilter != "" && !state.Partition.Active:
			err = s.start(ctx, work, state, now)
		default:
			err = s.list(ctx, work, state, now)
		}
	case StageChildren:
		err = s.children(ctx, work, state, now)
	case StageDetail, stageReference:
		// A checkpoint from the single-job sync: its list already completed,
		// and its detail ran in the same job. Close the list side; the detail
		// job takes the pending rows from the database.
		if state.Stage == stageReference && s.spec.Resource != replica.Orders {
			err = telemetry.NewCause("unexpected sync reference stage")
			break
		}
		err = s.finalizeUpgrade(ctx, work, state, now)
	default:
		err = telemetry.NewCause("unknown sync checkpoint")
	}
	if err != nil {
		err = stageFailure(stageWord(state.Stage), err)
	}
	if errors.Is(err, replica.ErrSweepChanged) {
		state.Stage, state.LastFull = "", time.Time{}
		state.Calls.add(s.calls)
		state.Outage = s.requests.after(state.Outage)
		if restartErr := work.SaveCheckpoint(now.Add(s.spec.Resource.Interval), func(context.Context, jobs.Tx) (json.RawMessage, error) {
			return encodeCheckpoint(state)
		}); restartErr != nil {
			return stageFailure(stageCheckpoint, telemetry.WrapCause("restart changed list sweep", restartErr))
		}
		if s.logger != nil {
			offset := state.Offset
			attrs := []slog.Attr{slog.String("resource", s.spec.Resource.Name), slog.String("account_id", work.AccountID)}
			if state.Partition.Active {
				offset -= state.Partition.Base
				attrs = append(attrs, slog.Int("partition_index", state.Partition.Index))
			}
			attrs = append(attrs, failureFields(&telemetry.Failure{Offset: &offset, Cause: err})...)
			attrs = append(attrs, state.Calls.fields()...)
			s.logger.LogAttrs(ctx, slog.LevelWarn, "replica sync sweep restarted", attrs...)
		}
		return nil
	}
	return s.saveFailure(ctx, work, state, err)
}

// stageFailure says which step failed, so that the worker can log it. The step
// is a fixed word, and the cause keeps every test of the failure working.
func stageFailure(stage string, err error) error {
	return &telemetry.Failure{Stage: stage, Cause: err}
}

// ensureDetailJobTx creates the detail job of the resource when it is
// missing, in the completing list transaction. The row appears together with
// the transferred progress and the wake, so no worker ever claims a detail
// job without its state.
func ensureDetailJobTx(ctx context.Context, tx jobs.Tx, account, kind string) error {
	if kind == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO jobs (kind, account_id, idempotency_key, payload, next_run_at)
 VALUES ($1, $2, $1, 'null', statement_timestamp()) ON CONFLICT DO NOTHING`, kind, account)
	return err
}

// wakeDetailJob brings a waiting detail job forward without resetting its
// checkpoint. A list that stored new rows calls it in the same transaction
// as the pages, so no stored detail waits a whole list interval.
func wakeDetailJob(ctx context.Context, tx jobs.Tx, account, kind string, now time.Time) error {
	_, err := tx.Exec(ctx, `UPDATE jobs SET next_run_at=$3
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2 AND next_run_at>$3`, account, kind, now)
	return err
}

// stageWord names the step that a checkpoint stage runs.
func stageWord(stage string) string {
	switch stage {
	case "":
		return stageStart
	case StageList, StageDetail, StageChildren, stageReference:
		return stage
	default:
		return stageUnknown
	}
}

func (s *cycle) save(work *jobs.Work, state Checkpoint, next time.Time, readSucceeded bool, write func(context.Context, jobs.Tx) error) error {
	return s.saveCheckpoint(work, next, readSucceeded, func(ctx context.Context, tx jobs.Tx) (json.RawMessage, error) {
		if write != nil {
			if err := write(ctx, tx); err != nil {
				return nil, err
			}
		}
		return s.encodeProgress(state)
	})
}

func (s *cycle) saveCheckpoint(work *jobs.Work, next time.Time, readSucceeded bool, write func(context.Context, jobs.Tx) (json.RawMessage, error)) error {
	return work.SaveCheckpoint(next, func(ctx context.Context, tx jobs.Tx) (json.RawMessage, error) {
		body, err := write(ctx, tx)
		if err != nil {
			return nil, err
		}
		if err := s.clearCoverageError(ctx, tx, work, readSucceeded); err != nil {
			return nil, err
		}
		return body, nil
	})
}

// saveDynamic commits like saveCheckpoint, but the write callback sets the
// next run after its writes, so one transaction can persist what it observed
// and schedule the consequence together.
func (s *cycle) saveDynamic(work *jobs.Work, state *Checkpoint, readSucceeded bool, write func(context.Context, jobs.Tx) (time.Time, error)) error {
	return work.SaveDynamic(func(ctx context.Context, tx jobs.Tx) (jobs.Progress, error) {
		next, err := write(ctx, tx)
		if err != nil {
			return jobs.Progress{}, err
		}
		body, err := s.encodeProgress(*state)
		if err != nil {
			return jobs.Progress{}, err
		}
		if err := s.clearCoverageError(ctx, tx, work, readSucceeded); err != nil {
			return jobs.Progress{}, err
		}
		return jobs.Progress{Checkpoint: body, NextRun: next}, nil
	})
}

func (s *cycle) clearCoverageError(ctx context.Context, tx jobs.Tx, work *jobs.Work, readSucceeded bool) error {
	// Only an Olist read can prove that authorization works again, or that a
	// failure is over while rows still wait for their retry.
	_, err := tx.Exec(ctx, `UPDATE replica_coverage SET last_error=NULL
 WHERE account_id=$1 AND resource=$2 AND last_error IS NOT NULL AND ($3 OR (last_error NOT IN ($4,$5)
 AND NOT EXISTS (SELECT FROM replica_row_failures f WHERE f.account_id=$1 AND f.resource=$2)))`,
		work.AccountID, s.spec.Resource.Name, readSucceeded, replica.CoverageAuthorizationRequired, telemetry.CauseText(jobs.ErrResourceUnavailable))
	return err
}

func (s *cycle) encodeProgress(state Checkpoint) (json.RawMessage, error) {
	if state.Stage == "" {
		state.Calls = callTotals{}
	} else {
		state.Calls.add(s.calls)
	}
	state.Outage = s.requests.after(state.Outage)
	return encodeCheckpoint(state)
}

func encodeCheckpoint(state Checkpoint) (json.RawMessage, error) {
	body, err := json.Marshal(state)
	if err != nil {
		return nil, telemetry.WrapCause("encode sync checkpoint", err)
	}
	return body, nil
}

func (s *cycle) start(ctx context.Context, work *jobs.Work, previous Checkpoint, now time.Time) error {
	state := previous
	state.Stage, state.Started = StageList, now
	state.Offset, state.Total, state.Sweep, state.Refreshed, state.ListPages = 0, 0, 0, 0, 0
	state.Related, state.Confirm = nil, nil
	state.Partition = listPartition{Active: s.spec.PartitionFilter != ""}
	state.Parent, state.ParentCursor, state.ParentOffset, state.ParentTotal, state.ParentRevision = 0, 0, 0, 0, 0
	if s.spec.StoreParentPage != nil {
		// A list that names its parent sweeps the parents instead of one list.
		state.Stage = StageChildren
	}
	full := s.spec.UpdateFilter == "" || now.Sub(state.LastFull) >= fullInterval
	if !full {
		// An older checkpoint can outlive the publication it describes.
		published, err := s.spec.ListPublished(ctx, s.pool, work.AccountID)
		if err != nil {
			return err
		}
		full = !published
	}
	if full {
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return err
		}
		state.Sweep = revision
	}
	return s.save(work, state, now, false, func(ctx context.Context, tx jobs.Tx) error {
		if state.Sweep != 0 {
			started, err := s.spec.Resource.StartSweep(ctx, tx, work.AccountID, state.Sweep, true)
			if err != nil {
				return err
			}
			if !started {
				return replica.ErrSweepChanged
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource) VALUES ($1,$2) ON CONFLICT DO NOTHING`, work.AccountID, s.spec.Resource.Name)
		return err
	})
}

func (s *cycle) list(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) (failure error) {
	params := make(url.Values)
	offset, partitions, err := s.listParameters(state, params)
	if err != nil {
		return err
	}
	var res *olist.Response
	defer func() { failure = observationFailure(failure, s.spec.ListOperation, res, 0, &offset) }()
	if !s.spec.Unpaginated {
		params.Set("limit", strconv.Itoa(PageSize))
		params.Set("offset", strconv.FormatInt(offset, 10))
	}
	incremental := state.Sweep == 0
	if incremental {
		params.Set(s.spec.UpdateFilter, s.spec.FormatUpdate(state.Watermark.Add(-updateOverlap)))
	}
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	res, err = s.read(ctx, work.AccountID, s.spec.ListOperation, nil, params)
	if err != nil {
		return err
	}
	if res.Status != http.StatusOK {
		return errUpstreamStatus
	}
	page, err := s.spec.DecodePage(res.Body, PageSize, offset)
	if err != nil {
		return err
	}
	done := state.advanceList(&page, offset, partitions, s.spec.Unpaginated)
	if !done && state.ListPages >= maxListPages {
		return replica.ErrSweepChanged
	}
	// A second miss needs a detail check before the sweep publishes. The later
	// leases of the list do the checks, so this lease only stores its page.
	confirm := false
	if done && !incremental && s.spec.Detail.Operation != "" {
		if _, confirm, err = s.spec.NextSweepMiss(ctx, s.pool, work.AccountID, state.Sweep, 0, page.IDs()); err != nil {
			return err
		}
	}
	store := func(ctx context.Context, tx jobs.Tx) error {
		if !incremental {
			if err := s.spec.Resource.CheckSweep(ctx, tx, work.AccountID, state.Sweep); err != nil {
				return err
			}
		}
		return s.spec.StorePage(ctx, tx, work.AccountID, page, revision, state.Sweep, incremental)
	}
	if !done || confirm {
		if confirm {
			state.Confirm = &sweepConfirmation{}
		}
		return s.saveCheckpoint(work, now, true, func(ctx context.Context, tx jobs.Tx) (json.RawMessage, error) {
			if err := store(ctx, tx); err != nil {
				return nil, err
			}
			return s.encodeProgress(state)
		})
	}
	return s.publishList(ctx, work, state, now, true, store)
}

// publishList completes a list run. store writes what the lease read, if
// anything. A full sweep then publishes with the second misses that
// state.Confirm checked.
func (s *cycle) publishList(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time, readSucceeded bool, store func(context.Context, jobs.Tx) error) error {
	duration := max(0, s.now().Sub(state.Started))
	publish := func(ctx context.Context, tx jobs.Tx, completed *Checkpoint) error {
		if store != nil {
			if err := store(ctx, tx); err != nil {
				return err
			}
		}
		if state.Sweep == 0 {
			return nil
		}
		var checked sweepConfirmation
		if state.Confirm != nil {
			checked = *state.Confirm
		}
		count, err := s.spec.Resource.PublishSweep(ctx, tx, work.AccountID, state.Sweep, checked.Missing, checked.Retained)
		completed.Total = count
		return err
	}
	return s.completeList(ctx, work, state, now, duration, readSucceeded, publish, nil)
}

// completeList closes the list side of a finished list run. The cursor of the
// last list stays in the checkpoint for progress display; the next start
// clears it. A running full sweep keeps the last complete generation readable
// until it publishes the new one.
//
// Lock order for every path: the account replica lock first, then the
// coverage row (sweep publish and list observation take the account lock
// before they write coverage), then the detail job row (create, transfer,
// wake). A detail save takes the same order: its stores first, its coverage
// recompute next, its own job row at commit. The detail job row is created
// in this transaction, together with the transferred progress and the wake,
// so no worker ever claims a detail job without its state.
func (s *cycle) completeList(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time, duration time.Duration, readSucceeded bool, publish func(context.Context, jobs.Tx, *Checkpoint) error, extra func(context.Context, jobs.Tx) error) error {
	state.Stage, state.Watermark = "", state.Started
	if state.Sweep != 0 {
		state.LastFull = state.Started
	}
	state.Parent, state.ParentCursor, state.ParentOffset, state.ParentTotal, state.ParentRevision = 0, 0, 0, 0, 0
	state.Partition, state.ListPages, state.Confirm = listPartition{}, 0, nil
	state.Refreshed = 0
	// Only a completed list page that came from Olist proves that
	// authorization works again. A child sweep that found no parent and the
	// legacy upgrade complete their bookkeeping with no Olist request, so
	// they never clear an authorization error. Callers pass the flag.
	err := s.saveDynamic(work, &state, readSucceeded, func(ctx context.Context, tx jobs.Tx) (time.Time, error) {
		if publish != nil {
			if err := publish(ctx, tx, &state); err != nil {
				return time.Time{}, err
			}
			if err := s.spec.Resource.ObserveList(ctx, tx, work.AccountID, &duration); err != nil {
				return time.Time{}, err
			}
		} else if err := s.spec.Resource.RefreshLoadState(ctx, tx, work.AccountID); err != nil {
			return time.Time{}, err
		}
		detailKind := DetailJobKind(s.spec.Resource)
		if err := ensureDetailJobTx(ctx, tx, work.AccountID, detailKind); err != nil {
			return time.Time{}, err
		}
		if extra != nil {
			if err := extra(ctx, tx); err != nil {
				return time.Time{}, err
			}
		}
		if err := wakeDetailJob(ctx, tx, work.AccountID, detailKind, now); err != nil {
			return time.Time{}, err
		}
		return nextListStart(s.now().UTC(), s.spec.Resource.Interval, duration), nil
	})
	if err == nil && s.logger != nil {
		state.Calls.add(s.calls)
		attrs := []slog.Attr{slog.String("resource", s.spec.Name), slog.String("account_id", work.AccountID),
			slog.Int64("records", state.Total), slog.Float64("duration_ms", float64(duration.Microseconds())/1000)}
		s.logger.LogAttrs(ctx, slog.LevelInfo, "replica sync cycle completed", append(attrs, state.Calls.fields()...)...)
	}
	return err
}

// finalizeUpgrade closes the list side of a checkpoint from the single-job
// sync after the upgrade. Its list already completed and published its sweep;
// only the bookkeeping (load state, next start, detail
// wake) is missing. Its detail progress moves to the new detail job in the
// same transaction, before that job can run: in-flight related reads resume
// there, and the rolling refresh clock continues.
func (s *cycle) finalizeUpgrade(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) error {
	duration := max(0, now.Sub(state.Started))
	return s.completeList(ctx, work, state, now, duration, false, nil, func(ctx context.Context, tx jobs.Tx) error {
		return carryDetailState(ctx, tx, work.AccountID, DetailJobKind(s.spec.Resource), state)
	})
}

// carryDetailState moves the detail progress of a legacy single-job
// checkpoint to the detail job: its in-flight related reads and its rolling
// refresh clock. Rows already stored stay stored; the detail job takes the
// rest from the database. Existing detail progress wins; the legacy values
// only fill what the detail job does not have yet.
func carryDetailState(ctx context.Context, tx jobs.Tx, account, detailKind string, state Checkpoint) error {
	if state.Related == nil && state.RefreshBefore.IsZero() && state.LastRefresh.IsZero() && state.Refreshed == 0 {
		return nil
	}
	var stored []byte
	err := tx.QueryRow(ctx, `SELECT checkpoint FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2 FOR UPDATE`, account, detailKind).Scan(&stored)
	if err != nil {
		return err
	}
	var detail Checkpoint
	if len(stored) > 0 && string(stored) != "null" {
		if err := json.Unmarshal(stored, &detail); err != nil {
			return telemetry.WrapCause("read sync detail checkpoint", err)
		}
	}
	if detail.Related == nil {
		detail.Related = state.Related
	}
	if detail.RefreshBefore.IsZero() {
		detail.RefreshBefore = state.RefreshBefore
	}
	if detail.LastRefresh.IsZero() {
		detail.LastRefresh = state.LastRefresh
	}
	if detail.Refreshed == 0 {
		detail.Refreshed = state.Refreshed
	}
	body, err := json.Marshal(detail)
	if err != nil {
		return telemetry.WrapCause("encode sync detail checkpoint", err)
	}
	_, err = tx.Exec(ctx, `UPDATE jobs SET checkpoint=$3
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, account, detailKind, body)
	return err
}

var errUpstreamStatus = telemetry.NewCause("unexpected Olist response status")

// hasStatus reports whether a failure in the chain has a matching Olist status.
func hasStatus(err error, match func(int) bool) bool {
	for current := err; current != nil; current = errors.Unwrap(current) {
		if f, ok := current.(*telemetry.Failure); ok && match(f.Status) {
			return true
		}
	}
	return false
}

func observationFailure(err error, operation string, res *olist.Response, id int64, offset *int64) error {
	if err == nil {
		return nil
	}
	if res != nil && res.Status == http.StatusForbidden {
		err = jobs.ErrResourceUnavailable
	}
	failure := &telemetry.Failure{Cause: err, RecordID: id, Offset: offset}
	if _, valid := catalog.ByID(operation); valid {
		failure.Operation = operation
	}
	if res != nil {
		failure.Status = res.Status
	}
	return failure
}

// pathParameter matches one path parameter of a documented route.
var pathParameter = regexp.MustCompile(`\{([^}]+)\}`)

// pathParameterNames lists the path parameters in the order that the path names
// them. The catalog lists them in another order, and only the path order pairs
// them with their values.
func pathParameterNames(path string) []string {
	var names []string
	for _, match := range pathParameter.FindAllStringSubmatch(path, -1) {
		names = append(names, match[1])
	}
	return names
}

func (s *cycle) read(ctx context.Context, account, operation string, pathValues []int64, params url.Values) (*olist.Response, error) {
	op, ok := catalog.ByID(operation)
	names := pathParameterNames(op.Path)
	if !ok || op.Method != http.MethodGet || len(pathValues) != len(names) {
		return nil, telemetry.NewCause("missing Olist sync operation")
	}
	path := op.Path
	for i, name := range names {
		path = strings.Replace(path, "{"+name+"}", strconv.FormatInt(pathValues[i], 10), 1)
	}
	res, report, err := s.fetch(ctx, account, olist.Request{Path: path, RawQuery: params.Encode()})
	s.calls.add(callTotals{report.Attempts, report.RateLimited, report.BudgetWait})
	s.requests.observe(classifyRequest(res, err))
	return res, err
}
