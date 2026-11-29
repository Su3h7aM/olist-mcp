// Package sync loads Olist data into the replica with durable jobs.
package sync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	PageSize      = 100
	fullInterval  = 24 * time.Hour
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
type Fetch func(context.Context, string, olist.Request) (*olist.Response, error)

type cycle struct {
	now   func() time.Time
	pool  *pgxpool.Pool
	fetch Fetch
	spec  replica.ResourceSpec
}

// run commits one page or detail per lease so another account can make progress.
func (s *cycle) run(ctx context.Context, work *jobs.Work) error {
	var state Checkpoint
	if work.Checkpoint != nil {
		if err := json.Unmarshal(work.Checkpoint, &state); err != nil {
			return stageFailure(stageCheckpoint, err)
		}
	}
	now := s.now().UTC()
	var err error
	switch state.Stage {
	case "":
		err = s.start(ctx, work, state, now)
	case StageList:
		err = s.list(ctx, work, state, now)
	case StageDetail:
		err = s.detail(ctx, work, state, now)
	case StageChildren:
		err = s.children(ctx, work, state, now)
	case stageReference:
		// Older order checkpoints refreshed contacts and products in this stage.
		if s.spec.Resource != replica.Orders {
			err = errors.New("unexpected sync reference stage")
			break
		}
		err = s.finish(ctx, work, state)
	default:
		err = errors.New("unknown sync checkpoint")
	}
	if err != nil {
		err = stageFailure(stageWord(state.Stage), err)
	}
	if errors.Is(err, replica.ErrSweepChanged) {
		state.Stage, state.LastFull = "", time.Time{}
		return save(work, state, now.Add(time.Minute), nil)
	}
	if err != nil && ctx.Err() == nil {
		message := s.spec.Resource.SyncFailure()
		if errors.Is(err, jobs.ErrPauseAccount) {
			message = replica.CoverageAuthorizationRequired
		}
		_ = work.Save(jobs.Progress{}, func(ctx context.Context, tx jobs.Tx) error {
			_, e := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,last_error) VALUES ($1,$2,$3)
   ON CONFLICT (account_id,resource) DO UPDATE SET last_error=excluded.last_error`, work.AccountID, s.spec.Resource.Name, message)
			return e
		})
	}
	return err
}

// stageFailure says which step failed, so that the worker can log it. The step
// is a fixed word, and the cause keeps every test of the failure working.
func stageFailure(stage string, err error) error {
	return &telemetry.Failure{Stage: stage, Cause: err}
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

func save(work *jobs.Work, state Checkpoint, next time.Time, write func(context.Context, jobs.Tx) error) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return work.Save(jobs.Progress{Checkpoint: body, NextRun: next}, write)
}

func (s *cycle) start(ctx context.Context, work *jobs.Work, previous Checkpoint, now time.Time) error {
	state := previous
	state.Stage, state.Started = StageList, now
	state.Offset, state.Total, state.Sweep, state.Refreshed = 0, 0, 0, 0
	state.Related = nil
	state.Parent, state.ParentCursor, state.ParentOffset, state.ParentTotal, state.ParentRevision = 0, 0, 0, 0, 0
	if s.spec.StoreParentPage != nil {
		// A list that names its parent sweeps the parents instead of one list.
		state.Stage = StageChildren
	}
	if s.spec.UpdateFilter == "" || now.Sub(state.LastFull) >= fullInterval {
		revision, err := replica.ReserveRevision(ctx, s.pool)
		if err != nil {
			return err
		}
		state.Sweep = revision
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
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

func (s *cycle) list(ctx context.Context, work *jobs.Work, state Checkpoint, now time.Time) error {
	params := make(url.Values)
	if !s.spec.Unpaginated {
		params.Set("limit", strconv.Itoa(PageSize))
		params.Set("offset", strconv.FormatInt(state.Offset, 10))
	}
	incremental := state.Sweep == 0
	if incremental {
		params.Set(s.spec.UpdateFilter, s.spec.FormatUpdate(state.Watermark.Add(-updateOverlap)))
	}
	revision, err := replica.ReserveRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	res, err := s.read(ctx, work.AccountID, s.spec.ListOperation, nil, params)
	if err != nil {
		return err
	}
	if res.Status != http.StatusOK {
		return fmt.Errorf("%s list status %d", s.spec.Resource.Name, res.Status)
	}
	page, err := s.spec.DecodePage(res.Body, PageSize, state.Offset)
	if err != nil {
		return err
	}
	if state.Offset != 0 && state.Total >= 0 && (page.TotalUnknown || page.Page.Total != state.Total) {
		return replica.ErrSweepChanged
	}
	state.Total = page.Page.Total
	state.Offset += int64(len(page.Items))
	if page.TotalUnknown {
		state.Total = -1
	}
	done := !page.TotalUnknown && (s.spec.Unpaginated || state.Offset >= state.Total)
	if done {
		state.Stage = StageDetail
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		if err := s.spec.StorePage(ctx, tx, work.AccountID, page, revision, state.Sweep, incremental); err != nil {
			return err
		}
		if !done {
			return nil
		}
		if !incremental {
			if err := s.spec.Resource.CompleteSweep(ctx, tx, work.AccountID, state.Sweep, state.Total, true); err != nil {
				return err
			}
		}
		duration := max(0, s.now().Sub(state.Started))
		return s.spec.Resource.ObserveList(ctx, tx, work.AccountID, state.Started, &duration)
	})
}

func (s *cycle) finish(ctx context.Context, work *jobs.Work, state Checkpoint) error {
	state.Stage, state.Watermark = "", state.Started
	if state.Sweep != 0 {
		state.LastFull = state.Started
	}
	ready, err := s.spec.Resource.SweepReady(ctx, s.pool, work.AccountID)
	if err != nil {
		return err
	}
	var duration *time.Duration
	if err := s.pool.QueryRow(ctx, `SELECT lag FROM replica_coverage WHERE account_id=$1 AND resource=$2`,
		work.AccountID, s.spec.Resource.Name).Scan(&duration); err != nil {
		return err
	}
	now := s.now().UTC()
	next := nextListStart(now, state.Started, s.spec.Resource.Interval, duration)
	// A changed incremental item can need a new upstream position.
	if !ready {
		state.LastFull = time.Time{}
		next = now
	}
	return save(work, state, next, func(ctx context.Context, tx jobs.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE replica_coverage SET initial_load_done=true,last_sync=statement_timestamp(),last_error=NULL WHERE account_id=$1 AND resource=$2`, work.AccountID, s.spec.Resource.Name)
		return err
	})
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
		return nil, errors.New("missing Olist sync operation")
	}
	path := op.Path
	for i, name := range names {
		path = strings.Replace(path, "{"+name+"}", strconv.FormatInt(pathValues[i], 10), 1)
	}
	return s.fetch(ctx, account, olist.Request{Path: path, RawQuery: params.Encode()})
}
