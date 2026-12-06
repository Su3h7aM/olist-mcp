//go:build integration

package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/storage"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestRowBackoffAllowsOtherDetails(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	var calls []string
	fail := true
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		calls = append(calls, req.Path)
		if req.Path == "/pedidos" {
			return &olist.Response{Status: 200, Body: []byte(`{"itens":[{"id":1,"numeroPedido":1},{"id":2,"numeroPedido":2},{"id":3,"numeroPedido":3}],"paginacao":{"limit":100,"offset":0,"total":3}}`)}, nil
		}
		if req.Path == "/pedidos/3" && fail {
			return &olist.Response{Status: 500}, nil
		}
		id := strings.TrimPrefix(req.Path, "/pedidos/")
		return &olist.Response{Status: 200, Body: []byte(fmt.Sprintf(`{"id":%s,"numeroPedido":%s}`, id, id))}, nil
	})
	kind := replicasync.JobKind(replica.Orders)
	detail := replicasync.DetailJobKind(replica.Orders)
	if _, err := jobs.NewQueue(pool).Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	for _, job := range []struct {
		kind string
		n    int
	}{{kind, 2}, {detail, 7}} {
		for range job.n {
			if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp()-interval '1 second',state='pending',attempts=0 WHERE kind=$1 AND state<>'running'`, job.kind); err != nil {
				t.Fatal(err)
			}
			driveMap(t, ctx, jobs.NewQueue(pool), map[string]jobs.Handler{job.kind: handlers[job.kind]}, 1, nil)
		}
	}
	var pending int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.orders WHERE detail_pending`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 1 {
		t.Fatalf("want one pending detail, got %d; calls %v", pending, calls)
	}
	var done bool
	if err := pool.QueryRow(ctx, `SELECT initial_load_done FROM replica_coverage WHERE account_id=$1 AND resource='orders'`, firstReplicaAccount).Scan(&done); err != nil || !done {
		t.Fatalf("initial load: %v %v", done, err)
	}
	counts, err := storage.New(pool, nil).ReplicaCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, count := range counts {
		if count.AccountID == firstReplicaAccount && count.Resource == "orders" {
			found = count.Backoff == 1
		}
	}
	if !found {
		t.Fatalf("backoff count missing: %+v", counts)
	}
	var count int
	var firstDelay time.Duration
	if err := pool.QueryRow(ctx, `SELECT failure_count, retry_at-statement_timestamp() FROM replica_row_failures WHERE resource='orders' AND olist_id=3`).Scan(&count, &firstDelay); err != nil {
		t.Fatal(err)
	}
	if count != 1 || firstDelay <= 0 {
		t.Fatalf("first backoff: %d %v", count, firstDelay)
	}
	expireRowBackoff(t, pool, detail)
	runBackoffSteps(t, pool, handlers, detail, 1)
	var secondDelay time.Duration
	if err := pool.QueryRow(ctx, `SELECT failure_count, retry_at-statement_timestamp() FROM replica_row_failures WHERE resource='orders' AND olist_id=3`).Scan(&count, &secondDelay); err != nil {
		t.Fatal(err)
	}
	if count != 2 || secondDelay <= firstDelay {
		t.Fatalf("second backoff: %d %v, first %v", count, secondDelay, firstDelay)
	}
	fail = false
	expireRowBackoff(t, pool, detail)
	runBackoffSteps(t, pool, handlers, detail, 1)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica_row_failures WHERE resource='orders'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("failure state after success: %d %v", count, err)
	}

}

// expireRowBackoff makes every row that waits in backoff due again, and wakes
// the detail job that sleeps until then.
func expireRowBackoff(t *testing.T, pool *pgxpool.Pool, detailKind string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `UPDATE replica_row_failures SET retry_at=statement_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE jobs SET next_run_at=statement_timestamp() WHERE kind=$1`, detailKind); err != nil {
		t.Fatal(err)
	}
}

func runBackoffSteps(t *testing.T, pool *pgxpool.Pool, handlers map[string]jobs.Handler, kind string, n int) {
	t.Helper()
	for range n {
		if _, err := pool.Exec(t.Context(), `UPDATE jobs SET next_run_at=statement_timestamp()-interval '1 second',state='pending',attempts=0 WHERE kind=$1 AND state<>'running'`, kind); err != nil {
			t.Fatal(err)
		}
		driveMap(t, t.Context(), jobs.NewQueue(pool), map[string]jobs.Handler{kind: handlers[kind]}, 1, nil)
	}
}
