// Package sync loads Olist data into the replica with durable jobs.
package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const (
	PageSize      = 100
	fullInterval  = 24 * time.Hour
	updateOverlap = 48 * time.Hour
)

// Fetch performs an Olist read on the sync lane. A reauthorization error must
// match jobs.ErrPauseAccount.
type Fetch func(context.Context, string, olist.Request) (*olist.Response, error)

type cycle struct {
	oldestDetail    func(context.Context, jobs.Tx, string, int64) (*time.Time, error)
	pool            *pgxpool.Pool
	fetch           Fetch
	resource        replica.Resource
	listOperation   string
	updateFilter    string
	updateParameter func(time.Time) string
	decodePage      func([]byte, int64, int64) (replica.ListPage, error)
	storePage       func(context.Context, replica.Tx, string, replica.ListPage, int64, int64, bool) error
}

type runStage func(context.Context, *jobs.Work, checkpoint, time.Time) error

type checkpoint struct {
	Stage                        string
	Offset, Total, Sweep         int64
	Started, Watermark, LastFull time.Time
	RefreshBefore, LastRefresh   time.Time
	Refreshed                    int
}

// run commits one page or detail per lease so another account can make progress.
func (s *cycle) run(ctx context.Context, work *jobs.Work, detail runStage) error {
	var state checkpoint
	if work.Checkpoint != nil {
		if err := json.Unmarshal(work.Checkpoint, &state); err != nil {
			return err
		}
	}
	now := time.Now().UTC()
	var err error
	switch state.Stage {
	case "":
		err = s.start(ctx, work, state, now)
	case "list":
		err = s.list(ctx, work, state, now)
	case "detail":
		err = detail(ctx, work, state, now)
	case "reference":
		// Older order checkpoints refreshed contacts and products in this stage.
		if s.resource != replica.Orders {
			return errors.New("unexpected sync reference stage")
		}
		err = s.finish(ctx, work, state, now)
	default:
		err = errors.New("unknown sync checkpoint")
	}
	if errors.Is(err, replica.ErrSweepChanged) {
		state.Stage, state.LastFull = "", time.Time{}
		return save(work, state, now.Add(time.Minute), nil)
	}
	if err != nil && ctx.Err() == nil {
		message := s.resource.SyncFailure()
		if errors.Is(err, jobs.ErrPauseAccount) {
			message = replica.CoverageAuthorizationRequired
		}
		_ = work.Save(jobs.Progress{}, func(ctx context.Context, tx jobs.Tx) error {
			_, e := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,last_error) VALUES ($1,$2,$3)
   ON CONFLICT (account_id,resource) DO UPDATE SET last_error=excluded.last_error`, work.AccountID, s.resource.Name, message)
			return e
		})
	}
	return err
}

func save(work *jobs.Work, state checkpoint, next time.Time, write func(context.Context, jobs.Tx) error) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return work.Save(jobs.Progress{Checkpoint: body, NextRun: next}, write)
}

func (s *cycle) start(ctx context.Context, work *jobs.Work, previous checkpoint, now time.Time) error {
	state := previous
	state.Stage, state.Started = "list", now
	state.Offset, state.Total, state.Sweep, state.Refreshed = 0, 0, 0, 0
	if s.updateFilter == "" || now.Sub(state.LastFull) >= fullInterval {
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return err
		}
		state.Sweep = revision
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		if state.Sweep != 0 {
			started, err := s.resource.StartSweep(ctx, tx, work.AccountID, state.Sweep, true)
			if err != nil {
				return err
			}
			if !started {
				return replica.ErrSweepChanged
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource) VALUES ($1,$2) ON CONFLICT DO NOTHING`, work.AccountID, s.resource.Name)
		return err
	})
}

func (s *cycle) list(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	params := url.Values{"limit": {strconv.Itoa(PageSize)}, "offset": {strconv.FormatInt(state.Offset, 10)}}
	incremental := state.Sweep == 0
	if incremental {
		params.Set(s.updateFilter, s.updateParameter(state.Watermark.Add(-updateOverlap)))
	}
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	res, err := s.read(ctx, work.AccountID, s.listOperation, 0, params)
	if err != nil {
		return err
	}
	if res.Status != http.StatusOK {
		return fmt.Errorf("%s list status %d", s.resource.Name, res.Status)
	}
	page, err := s.decodePage(res.Body, PageSize, state.Offset)
	if err != nil {
		return err
	}
	if state.Offset != 0 && page.Page.Total != state.Total {
		return replica.ErrSweepChanged
	}
	state.Total = page.Page.Total
	state.Offset += int64(len(page.Items))
	done := state.Offset >= state.Total
	if done {
		state.Stage = "detail"
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		if err := s.storePage(ctx, tx, work.AccountID, page, revision, state.Sweep, incremental); err != nil {
			return err
		}
		if done && !incremental {
			return s.resource.CompleteSweep(ctx, tx, work.AccountID, state.Sweep, state.Total, true)
		}
		return nil
	})
}

func (s *cycle) finish(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	state.Stage, state.Watermark = "", state.Started
	if state.Sweep != 0 {
		state.LastFull = state.Started
	}
	ready, err := s.resource.SweepReady(ctx, s.pool, work.AccountID)
	if err != nil {
		return err
	}
	next := now.Add(s.resource.Interval)
	// A changed incremental item can need a new upstream position.
	if !ready {
		state.LastFull = time.Time{}
		next = now
	}
	return save(work, state, next, func(ctx context.Context, tx jobs.Tx) error {
		coveredSince := state.Watermark
		if s.oldestDetail != nil {
			oldest, err := s.oldestDetail(ctx, tx, work.AccountID, state.Sweep)
			if err != nil {
				return err
			}
			if oldest != nil && oldest.Before(coveredSince) {
				coveredSince = *oldest
			}
		}
		_, err := tx.Exec(ctx, `UPDATE replica_coverage SET initial_load_done=true,last_sync=statement_timestamp(),
   lag=GREATEST(statement_timestamp()-$2::timestamptz,interval '0'),last_error=NULL WHERE account_id=$1 AND resource=$3`, work.AccountID, coveredSince, s.resource.Name)
		return err
	})
}

func (s *cycle) read(ctx context.Context, account, operation string, id int64, params url.Values) (*olist.Response, error) {
	op, ok := catalog.ByID(operation)
	if !ok || op.Method != http.MethodGet {
		return nil, errors.New("missing Olist sync operation")
	}
	path := op.Path
	if id != 0 && len(op.PathParams) == 1 {
		path = strings.Replace(path, "{"+op.PathParams[0].Name+"}", strconv.FormatInt(id, 10), 1)
	}
	return s.fetch(ctx, account, olist.Request{Path: path, RawQuery: params.Encode()})
}
