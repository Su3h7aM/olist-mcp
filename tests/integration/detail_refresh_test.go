//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/advisory"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// A 200 detail that the replica refuses as older than the stored record must
// not keep its row first in line: the row would use every turn of the job.
func TestDetailThatDoesNotApplyWaitsForRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pending bool
	}{{name: "refresh"}, {name: "pending", pending: true}} {
		t.Run(tc.name, func(t *testing.T) {
			pool := newOrderReplicaPool(t)
			ctx := t.Context()
			queue := jobs.NewQueue(pool)
			kind := replicasync.DetailJobKind(replica.Contacts)
			// Contact 1 goes first in both selections. Only its stored change
			// time is newer than the time that its detail route returns.
			if _, err := pool.Exec(ctx, `INSERT INTO replica.contacts
 (account_id,olist_id,raw,list_item,detail,detail_loaded,revision,detail_pending,detail_checked_at,olist_updated_at)
 SELECT $1,n,jsonb_build_object('id',n),jsonb_build_object('id',n),jsonb_build_object('id',n),true,0,$3,
 statement_timestamp()-$2::interval-(3-n)*interval '1 hour',
 CASE n WHEN 1 THEN TIMESTAMPTZ '2026-11-02' ELSE TIMESTAMPTZ '2025-01-01'+(2-n)*interval '1 day' END
 FROM generate_series(1,2) n`, firstReplicaAccount, replica.Contacts.Cadence.DetailRound, tc.pending); err != nil {
				t.Fatal(err)
			}
			if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
				t.Fatal(err)
			}
			var calls []string
			handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
				calls = append(calls, req.Path)
				var id int
				if _, err := fmt.Sscanf(req.Path, "/contatos/%d", &id); err != nil {
					return nil, err
				}
				return &olist.Response{Status: http.StatusOK, Body: fmt.Appendf(nil, `{"id":%d,"dataAtualizacao":"2026-11-01 00:00:00"}`, id)}, nil
			})
			driveMap(t, ctx, queue, map[string]jobs.Handler{kind: func(ctx context.Context, work *jobs.Work) error {
				// The refused row is a failure of the first run.
				_ = handlers[kind](ctx, work)
				return nil
			}}, 2, nil)
			if want := []string{"/contatos/1", "/contatos/2"}; !slices.Equal(calls, want) {
				t.Fatalf("detail checks = %v, want %v", calls, want)
			}
			var failed []int64
			if err := pool.QueryRow(ctx, `SELECT array_agg(olist_id) FROM replica_row_failures
 WHERE account_id=$1 AND resource=$2 AND retry_at>statement_timestamp()`, firstReplicaAccount, replica.Contacts.Name).Scan(&failed); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(failed, []int64{1}) {
				t.Fatalf("rows in backoff = %v, want [1]", failed)
			}
		})
	}
}

// Deleted rows, rows that one list missed and rows that no list gave are not
// due. A detail checkpoint that still has the fields of the old batches runs.
func TestDetailRefreshSkipsUnlistedRowsWithOldCheckpoint(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	kind := replicasync.DetailJobKind(replica.Contacts)
	if _, err := pool.Exec(ctx, `INSERT INTO replica.contacts
 (account_id,olist_id,raw,list_item,detail,detail_loaded,revision,detail_checked_at,deleted_at,missed_scans)
 SELECT $1,n,'{}',CASE WHEN n<>3 THEN jsonb_build_object('id',n) END,'{}',true,0,
 statement_timestamp()-$2::interval-interval '1 hour',
 CASE WHEN n=1 THEN statement_timestamp() END,CASE WHEN n=2 THEN 1 ELSE 0 END
 FROM generate_series(1,4) n`, firstReplicaAccount, replica.Contacts.Cadence.DetailRound); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=
 '{"Stage":"","RefreshBefore":"2026-11-01T00:00:00Z","LastRefresh":"2026-11-01T00:00:00Z","Refreshed":20}' WHERE kind=$1`, kind); err != nil {
		t.Fatal(err)
	}
	var calls []string
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		calls = append(calls, req.Path)
		return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":4}`)}, nil
	})
	driveMap(t, ctx, queue, map[string]jobs.Handler{kind: handlers[kind]}, 2, nil)
	if want := []string{"/contatos/4"}; !slices.Equal(calls, want) {
		t.Fatalf("detail checks = %v, want %v", calls, want)
	}
}

// A list that completes while the detail job closes its run cannot wake that
// job: its lease still holds the row. The drain must see the new pending row,
// or the row waits for the list period.
func TestDetailDrainSeesPendingRowsThatArrivedDuringTheRun(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	resource := replica.SyncedResource("price_lists")
	kind := replicasync.DetailJobKind(resource)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	holder, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = holder.Rollback(context.WithoutCancel(ctx)) })
	// The recompute takes the account replica lock, so the drain waits for it
	// after its selection found no row.
	if err := resource.RefreshLoadState(ctx, holder, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	handlers := replicasync.Handlers(pool, func(context.Context, string, olist.Request) (*olist.Response, error) {
		return nil, fmt.Errorf("a drain reads nothing from Olist")
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		driveMap(t, ctx, queue, map[string]jobs.Handler{kind: handlers[kind]}, 1, nil)
	}()
	waitForReplicaLockWaiter(t, ctx, pool)
	if _, err := holder.Exec(ctx, `INSERT INTO `+resource.Table()+`
 (account_id,olist_id,raw,list_item,revision,detail_pending) VALUES ($1,1,'{}','{"id":1}',0,true)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if err := holder.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	<-done
	var wait time.Duration
	if err := pool.QueryRow(ctx, `SELECT next_run_at-statement_timestamp() FROM jobs WHERE kind=$1`, kind).Scan(&wait); err != nil {
		t.Fatal(err)
	}
	if wait > 2*time.Minute {
		t.Fatalf("detail job sleeps %s with a pending row", wait)
	}
}

func waitForReplicaLockWaiter(t *testing.T, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiters int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND NOT granted AND classid=$1::oid
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`, advisory.ReplicaAccount).Scan(&waiters); err != nil {
			t.Fatal(err)
		}
		if waiters > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no job waits for the account replica lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
