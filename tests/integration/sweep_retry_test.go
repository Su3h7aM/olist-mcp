//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// listJobState reads the saved stage, restart count and next run of a list job.
func listJobState(t *testing.T, ctx context.Context, pool *pgxpool.Pool, kind string) (string, int, time.Time) {
	t.Helper()
	var stage string
	var restarts int
	var next time.Time
	if err := pool.QueryRow(ctx, `SELECT COALESCE(checkpoint->>'Stage',''),COALESCE((checkpoint->>'Restarts')::int,0),next_run_at
 FROM jobs WHERE account_id=$1 AND kind=$2`, firstReplicaAccount, kind).Scan(&stage, &restarts, &next); err != nil {
		t.Fatal(err)
	}
	return stage, restarts, next
}

// Sweep restarts in sequence wait longer each time, up to the cap, and a
// completed list resets the backoff.
func TestSweepRestartBackoffGrows(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path != "/pedidos" {
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(splitOrderListBody(11))}, nil
	}, clock.Now)
	kind := replicasync.JobKind(replica.Orders)
	id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind})
	if err != nil {
		t.Fatal(err)
	}
	run := map[string]jobs.Handler{kind: handlers[kind]}
	for i, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 16 * time.Minute} {
		// Sweep 1 has no active cursor, so the page store finds the sweep changed.
		if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp(),
 checkpoint=COALESCE(checkpoint,'{}'::jsonb) || '{"Stage":"list","Sweep":1,"Offset":0,"Total":-1}'::jsonb WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
		driveMap(t, ctx, queue, run, 1, nil)
		stage, restarts, next := listJobState(t, ctx, pool, kind)
		if stage != "" || restarts != min(i+1, 5) || !next.Equal(clock.Now().Add(want)) {
			t.Fatalf("restart %d: stage %q, restarts %d, next in %v, want %v", i+1, stage, restarts, next.Sub(clock.Now()), want)
		}
	}
	wakeTestJob(t, ctx, pool, kind)
	// The start and the list page that publishes.
	driveMap(t, ctx, queue, run, 2, nil)
	if stage, restarts, next := listJobState(t, ctx, pool, kind); stage != "" || restarts != 0 || !next.Equal(clock.Now().Add(replica.Orders.Cadence.List)) {
		t.Fatalf("completed list: stage %q, restarts %d, next in %v", stage, restarts, next.Sub(clock.Now()))
	}
}

// A walk waits for its parent list with no Olist call, and the wait backs off
// while the parent list stays unpublished, for example when the account cannot
// read it.
func TestWalkWaitForParentBacksOff(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	resource := replica.SyncedResource("crm_actions")
	var calls int
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		calls++
		return nil, fmt.Errorf("unexpected request %q", req.Path)
	}, clock.Now)
	kind := replicasync.JobKind(resource)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	run := map[string]jobs.Handler{kind: handlers[kind]}
	for i, want := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 16 * time.Minute} {
		if i > 0 {
			wakeTestJob(t, ctx, pool, kind)
		}
		driveMap(t, ctx, queue, run, 1, nil)
		stage, _, next := listJobState(t, ctx, pool, kind)
		if stage != "" || calls != 0 || !next.Equal(clock.Now().Add(want)) {
			t.Fatalf("wait %d: stage %q, calls %d, next in %v, want %v", i+1, stage, calls, next.Sub(clock.Now()), want)
		}
	}
	var observed bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica_coverage WHERE account_id=$1 AND resource=$2 AND list_observed_at IS NOT NULL)`,
		firstReplicaAccount, resource.Name).Scan(&observed); err != nil || observed {
		t.Fatalf("walk published before its parent list: %t, %v", observed, err)
	}
	// The parent list publishes with no subject, so the walk completes with no call.
	if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_revision,list_observed_at) VALUES ($1,'crm_subjects',1,statement_timestamp())`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	wakeTestJob(t, ctx, pool, kind)
	driveMap(t, ctx, queue, run, 2, nil)
	if stage, restarts, next := listJobState(t, ctx, pool, kind); stage != "" || restarts != 0 || calls != 0 || !next.Equal(clock.Now().Add(resource.Cadence.List)) {
		t.Fatalf("completed walk: stage %q, restarts %d, calls %d, next in %v", stage, restarts, calls, next.Sub(clock.Now()))
	}
}

// A run is incremental until LastFull is one full period old. At that age the
// run is a full sweep.
func TestFullSweepAtFullPeriodBoundary(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	// The clock starts two full periods behind the database, so every run that
	// the clock schedules is due.
	clock.Add(-2 * replica.Orders.Cadence.Full)
	queue := jobs.NewQueue(pool)
	var runs []bool
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path != "/pedidos" {
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		params, _ := url.ParseQuery(req.RawQuery)
		full := params.Get("dataAtualizacao") == ""
		runs = append(runs, full)
		if !full {
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitEmptyOrderListBody)}, nil
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(splitOrderListBody(11))}, nil
	}, clock.Now)
	resource := replica.Orders
	if resource.Cadence.Full <= 0 {
		t.Fatal("orders have no incremental runs")
	}
	kind := replicasync.JobKind(resource)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	run := map[string]jobs.Handler{kind: handlers[kind]}
	// The first run is full. It sets LastFull to the clock at its start.
	driveMap(t, ctx, queue, run, 2, nil)
	lastFull := clock.Now()
	for _, at := range []time.Duration{resource.Cadence.Full - time.Microsecond, resource.Cadence.Full} {
		clock.now = lastFull.Add(at)
		wakeTestJob(t, ctx, pool, kind)
		driveMap(t, ctx, queue, run, 2, nil)
	}
	if want := []bool{true, false, true}; fmt.Sprint(runs) != fmt.Sprint(want) {
		t.Fatalf("full runs = %v, want %v", runs, want)
	}
}
