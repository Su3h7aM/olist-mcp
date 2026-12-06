//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// testClock is a synthetic clock shared by the sync handlers and the read
// path. The runner and the handlers run in the test goroutine, so a plain
// value is enough. Starting the clock behind the database clock keeps every
// scheduled run naturally due; moving it forward simulates time passing.
type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }
func (c *testClock) Add(d time.Duration) {
	c.now = c.now.Add(d)
}

// wakeStaleList brings a list job forward so a later sweep can be tested.
func wakeStaleList(t *testing.T, ctx context.Context, pool *pgxpool.Pool, clock *testClock, resource replica.Resource, jump time.Duration) {
	t.Helper()
	clock.Add(jump)
	wakeTestJob(t, ctx, pool, replicasync.JobKind(resource))
	clock.Add(-jump)
}

func wakeTestJob(t *testing.T, ctx context.Context, pool *pgxpool.Pool, kind string) {
	t.Helper()
	tag, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE account_id=$1 AND kind=$2 AND state='pending' AND attempts=0`, firstReplicaAccount, kind)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("wake job %s: %v", kind, err)
	}
}

// driveMap runs one runner with the production handler set until count leases
// complete, recording each claimed kind. Tests make jobs due as needed.
func driveMap(t *testing.T, ctx context.Context, queue *jobs.Queue, handlers map[string]jobs.Handler, count int, kinds *[]string) {
	t.Helper()
	runCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	wrapped := make(map[string]jobs.Handler, len(handlers))
	for kind, handler := range handlers {
		kind, handler := kind, handler
		wrapped[kind] = func(ctx context.Context, work *jobs.Work) error {
			if kinds != nil {
				*kinds = append(*kinds, work.Kind)
			}
			err := handler(ctx, work)
			count--
			if count == 0 {
				stop()
			}
			return err
		}
	}
	runner, err := jobs.NewRunner(queue, config, wrapped)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Run(runCtx); err != nil || count != 0 {
		t.Fatalf("runner stopped with %d leases left: %v", count, err)
	}
}

func splitOrderListBody(ids ...int) string {
	items := make([]string, 0, len(ids))
	for _, id := range ids {
		items = append(items, fmt.Sprintf(`{"id":%d,"numeroPedido":%d,"situacao":3,"dataCriacao":"2026-11-20"}`, id, id))
	}
	return fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, strings.Join(items, ","), len(ids))
}

const splitEmptyOrderListBody = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`

func splitOrderDetailBody(id int) []byte {
	return []byte(fmt.Sprintf(`{"id":%d,"numeroPedido":%d}`, id, id))
}

// splitOrderFetch answers list pages from bodies with an incremental query
// answered as no changes, and every detail with a fresh observation.
func splitOrderFetch(lists *[]string, bodies map[string]string) func(context.Context, string, olist.Request) (*olist.Response, error) {
	return func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path == "/pedidos" {
			params, err := url.ParseQuery(req.RawQuery)
			if err != nil {
				return nil, err
			}
			if params.Get("dataAtualizacao") != "" {
				return &olist.Response{Status: http.StatusOK, Body: []byte(splitEmptyOrderListBody)}, nil
			}
			body := bodies[req.RawQuery]
			if body == "" {
				return nil, fmt.Errorf("unexpected list query %q", req.RawQuery)
			}
			if lists != nil {
				*lists = append(*lists, req.RawQuery)
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
		}
		id := strings.TrimPrefix(req.Path, "/pedidos/")
		return &olist.Response{Status: http.StatusOK, Body: splitOrderDetailBody(mustAtoi(id))}, nil
	}
}

func mustAtoi(s string) int {
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		panic(err)
	}
	return n
}

func splitDetailPending(t *testing.T, ctx context.Context, pool *pgxpool.Pool, account string) int {
	t.Helper()
	var pending int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.orders WHERE account_id=$1 AND detail_pending`, account).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	return pending
}

func splitCoverage(t *testing.T, ctx context.Context, pool *pgxpool.Pool, account, resource string) (observed time.Time, done bool) {
	t.Helper()
	if err := pool.QueryRow(ctx, `SELECT COALESCE(list_observed_at, '0001-01-01'), COALESCE(initial_load_done, false)
 FROM replica_coverage WHERE account_id=$1 AND resource=$2`, account, resource).Scan(&observed, &done); err != nil {
		t.Fatal(err)
	}
	return observed, done
}

func splitCheckpoint(t *testing.T, ctx context.Context, pool *pgxpool.Pool, account, kind string) replicasync.Checkpoint {
	t.Helper()
	var text string
	if err := pool.QueryRow(ctx, `SELECT COALESCE(checkpoint::text,'{}') FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, account, kind).Scan(&text); err != nil {
		t.Fatal(err)
	}
	var saved replicasync.Checkpoint
	if err := json.Unmarshal([]byte(text), &saved); err != nil {
		t.Fatal(err)
	}
	return saved
}

func splitNextRun(t *testing.T, ctx context.Context, pool *pgxpool.Pool, account, kind string) time.Time {
	t.Helper()
	var next time.Time
	if err := pool.QueryRow(ctx, `SELECT next_run_at FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, account, kind).Scan(&next); err != nil {
		t.Fatal(err)
	}
	return next
}

func TestSplitJobsSurviveRestart(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var lists, details int
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path == "/pedidos" {
			lists++
			params, _ := url.ParseQuery(req.RawQuery)
			if params.Get("dataAtualizacao") != "" {
				return &olist.Response{Status: http.StatusOK, Body: []byte(splitEmptyOrderListBody)}, nil
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitOrderListBody(11, 22, 33))}, nil
		}
		details++
		id := strings.TrimPrefix(req.Path, "/pedidos/")
		return &olist.Response{Status: http.StatusOK, Body: splitOrderDetailBody(mustAtoi(id))}, nil
	}, clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	detailKind := replicasync.DetailJobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	// First runner: the list completes, then the detail job drains.
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	if lists != 1 || splitDetailPending(t, ctx, pool, firstReplicaAccount) != 3 {
		t.Fatalf("after list: lists %d, pending %d", lists, splitDetailPending(t, ctx, pool, firstReplicaAccount))
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 4, nil)
	if details != 3 || splitDetailPending(t, ctx, pool, firstReplicaAccount) != 0 {
		t.Fatalf("after details: details %d", details)
	}
	// Restart with both jobs scheduled: time passes so the test can run
	// the stale list again. A new runner takes both, the detail worker runs
	// after the last restart, and neither refetches.
	lists, details = 0, 0
	wakeStaleList(t, ctx, pool, clock, replica.Orders, 16*time.Minute)
	driveMap(t, ctx, queue, handlers, 3, nil)
	if details != 0 {
		t.Fatalf("restarted run refetched details: %d", details)
	}
	if _, done := splitCoverage(t, ctx, pool, firstReplicaAccount, "orders"); !done {
		t.Fatal("initial load did not stay done after restart")
	}
}

// A full sweep schedules its next run one list period after it completes and
// keeps its generation current, so the next run is incremental: the readiness
// check runs after the sweep publishes, not before.
func TestSplitFullSweepSchedulesIncrementalNextRun(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	handlers := replicasync.HandlersWithClock(pool, splitOrderFetch(nil, map[string]string{
		"limit=100&offset=0": splitOrderListBody(11, 22, 33),
	}), clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	next := splitNextRun(t, ctx, pool, firstReplicaAccount, listKind)
	if want := clock.Now().Add(replica.Orders.Cadence.List); !next.Equal(want) {
		t.Fatalf("full sweep scheduled its next run at %v, want %v", next, want)
	}
	// Time passes so the test can run the stale list again.
	wakeStaleList(t, ctx, pool, clock, replica.Orders, 16*time.Minute)
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 1, nil)
	if sweep := splitCheckpoint(t, ctx, pool, firstReplicaAccount, listKind).Sweep; sweep != 0 {
		t.Fatalf("next orders run is not incremental: sweep %d", sweep)
	}
}
