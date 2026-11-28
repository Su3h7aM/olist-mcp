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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const (
	OrdersJob     = "sync-orders"
	PageSize      = 100
	fullInterval  = 24 * time.Hour
	updateOverlap = 48 * time.Hour
)

// Fetch performs an Olist read on the sync lane. A reauthorization error must
// match jobs.ErrPauseAccount.
type Fetch func(context.Context, string, olist.Request) (*olist.Response, error)

// Orders synchronizes the order list and the resources referenced by details.
type Orders struct {
	pool  *pgxpool.Pool
	fetch Fetch
}

func NewOrders(pool *pgxpool.Pool, fetch Fetch) *Orders { return &Orders{pool: pool, fetch: fetch} }

type checkpoint struct {
	Stage                        string
	Offset, Total, Sweep         int64
	Reference                    int
	ReferenceIDs                 []int64
	ReferenceEnd                 bool
	Started, Watermark, LastFull time.Time
}

// Run commits one page or detail per lease so another account can make progress.
func (s *Orders) Run(ctx context.Context, work *jobs.Work) error {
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
		err = s.detail(ctx, work, state, now)
	case "reference":
		err = s.refreshReferences(ctx, work, state, now)
	default:
		err = errors.New("unknown order sync checkpoint")
	}
	if errors.Is(err, replica.ErrOrderSweepChanged) {
		state.Stage, state.LastFull = "", time.Time{}
		return save(work, state, now.Add(time.Minute), nil)
	}
	if err != nil && ctx.Err() == nil {
		message := replica.CoverageSyncFailed
		if errors.Is(err, jobs.ErrPauseAccount) {
			message = replica.CoverageAuthorizationRequired
		}
		_ = work.Save(jobs.Progress{}, func(ctx context.Context, tx jobs.Tx) error {
			_, e := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,last_error) VALUES ($1,$2,$3)
   ON CONFLICT (account_id,resource) DO UPDATE SET last_error=excluded.last_error`, work.AccountID, replica.Orders.Name, message)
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

func (s *Orders) start(ctx context.Context, work *jobs.Work, previous checkpoint, now time.Time) error {
	state := checkpoint{Stage: "list", Started: now, Watermark: previous.Watermark, LastFull: previous.LastFull}
	if now.Sub(state.LastFull) >= fullInterval {
		revision, err := replica.ReserveOrderRevision(ctx, s.pool)
		if err != nil {
			return err
		}
		state.Sweep = revision
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		if state.Sweep != 0 {
			started, err := replica.StartOrderSweep(ctx, tx, work.AccountID, state.Sweep, true)
			if err != nil {
				return err
			}
			if !started {
				return replica.ErrOrderSweepChanged
			}
		}
		_, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource) VALUES ($1,$2) ON CONFLICT DO NOTHING`, work.AccountID, replica.Orders.Name)
		return err
	})
}

func (s *Orders) list(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	params := url.Values{"limit": {strconv.Itoa(PageSize)}, "offset": {strconv.FormatInt(state.Offset, 10)}}
	incremental := state.Sweep == 0
	if incremental {
		params.Set("dataAtualizacao", state.Watermark.Add(-updateOverlap).Format(time.DateOnly))
	}
	revision, err := replica.ReserveOrderRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	res, err := s.read(ctx, work.AccountID, replica.ListOrders, 0, params)
	if err != nil {
		return err
	}
	if res.Status != http.StatusOK {
		return fmt.Errorf("order list status %d", res.Status)
	}
	page, err := replica.DecodeOrderPage(res.Body, PageSize, state.Offset)
	if err != nil {
		return err
	}
	if state.Offset != 0 && page.Page.Total != state.Total {
		return replica.ErrOrderSweepChanged
	}
	state.Total = page.Page.Total
	state.Offset += int64(len(page.Items))
	done := state.Offset >= state.Total
	if done {
		state.Stage = "detail"
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		if err := replica.StoreOrderPage(ctx, tx, work.AccountID, page, revision, state.Sweep, incremental); err != nil {
			return err
		}
		if done && !incremental {
			return replica.CompleteOrderSweep(ctx, tx, work.AccountID, state.Sweep, state.Total, true)
		}
		return nil
	})
}

func (s *Orders) detail(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	var id int64
	var listRevision *int64
	err := s.pool.QueryRow(ctx, `SELECT olist_id,list_revision FROM replica.pedido
 WHERE account_id=$1 AND detail_pending AND deleted_at IS NULL
 ORDER BY (situacao IN (0,3,4,7)) DESC NULLS LAST,data_criacao DESC NULLS LAST,olist_id DESC LIMIT 1`, work.AccountID).Scan(&id, &listRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		if state.Watermark.IsZero() {
			return s.finish(ctx, work, state, now)
		}
		state.Stage, state.Offset = "reference", 0
		return save(work, state, now, nil)
	}
	if err != nil {
		return err
	}
	revision, err := replica.ReserveOrderRevision(ctx, s.pool)
	if err != nil {
		return err
	}
	res, err := s.read(ctx, work.AccountID, replica.GetOrder, id, nil)
	if err != nil {
		return err
	}
	if res.Status == http.StatusNotFound {
		// A detail can vanish between the list and the detail call. Only complete
		// sweeps count toward a tombstone.
		return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE replica.pedido SET detail=NULL,markers=NULL,detail_pending=false,revision=$4
   WHERE account_id=$1 AND olist_id=$2 AND list_revision IS NOT DISTINCT FROM $3 AND revision < $4 AND write_revision <= $4`, work.AccountID, id, listRevision, revision)
			return err
		})
	}
	if res.Status != http.StatusOK {
		return fmt.Errorf("order detail status %d", res.Status)
	}
	deps, err := s.dependencies(ctx, work.AccountID, res.Body)
	if err != nil {
		return err
	}
	return save(work, state, now, func(ctx context.Context, tx jobs.Tx) error {
		for _, dep := range deps {
			if _, err := replica.StoreReference(ctx, tx, work.AccountID, dep.resource, dep.revision, dep.body, true); err != nil {
				return err
			}
		}
		return replica.StoreOrderDetail(ctx, tx, work.AccountID, id, revision, res.Body)
	})
}

func (s *Orders) finish(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	state.Stage, state.Watermark = "", state.Started
	if state.Sweep != 0 {
		state.LastFull = state.Started
	}
	var ready bool
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE((SELECT ready FROM replica.pedido_scan WHERE account_id=$1),false)`, work.AccountID).Scan(&ready); err != nil {
		return err
	}
	next := now.Add(replica.Orders.Interval)
	// A new order in an incremental page needs a new upstream position.
	if !ready {
		state.LastFull = time.Time{}
		next = now
	}
	return save(work, state, next, func(ctx context.Context, tx jobs.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE replica_coverage SET initial_load_done=true,last_sync=statement_timestamp(),
   lag=GREATEST(statement_timestamp()-$2::timestamptz,interval '0'),last_error=NULL WHERE account_id=$1 AND resource=$3`, work.AccountID, state.Watermark, replica.Orders.Name)
		return err
	})
}

func (s *Orders) read(ctx context.Context, account, operation string, id int64, params url.Values) (*olist.Response, error) {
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
