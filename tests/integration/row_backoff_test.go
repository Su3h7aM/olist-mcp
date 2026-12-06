//go:build integration

package integration

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/jackc/pgx/v5/pgxpool"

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

func TestParentWalkSkipsMissingAndDeleted(t *testing.T) {
	pool := newOrderReplicaPool(t)
	var calls []string
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		calls = append(calls, req.Path)
		switch req.Path {
		case "/crm/assuntos":
			return &olist.Response{Status: 200, Body: []byte(`{"itens":[{"id":1},{"id":2}],"paginacao":{"limit":100,"offset":0,"total":2}}`)}, nil
		case "/crm/assuntos/1/acoes":
			return &olist.Response{Status: 404}, nil
		default:
			return &olist.Response{Status: 200, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)}, nil
		}
	})
	subjects := replicasync.JobKind(replica.SyncedResource("crm_subjects"))
	actions := replicasync.JobKind(replica.SyncedResource("crm_actions"))
	for _, kind := range []string{subjects, actions} {
		if _, err := jobs.NewQueue(pool).Enqueue(t.Context(), jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
			t.Fatal(err)
		}
		if kind == subjects {
			runBackoffSteps(t, pool, handlers, kind, 2)
		}
	}
	runBackoffSteps(t, pool, handlers, actions, 6)
	if !containsCall(calls, "/crm/assuntos/2/acoes") {
		t.Fatalf("second parent not visited: %v", calls)
	}
}
func containsCall(calls []string, want string) bool {
	for _, call := range calls {
		if call == want {
			return true
		}
	}
	return false
}

func TestRollingRefreshSkipsFailingRow(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	fail := false
	var calls []string
	upstream := splitOrderFetch(nil, map[string]string{"limit=100&offset=0": splitOrderListBody(1, 2, 3)})
	handlers := replicasync.Handlers(pool, func(ctx context.Context, account string, req olist.Request) (*olist.Response, error) {
		if strings.HasPrefix(req.Path, "/pedidos/") {
			calls = append(calls, req.Path)
			if fail && req.Path == "/pedidos/3" {
				return &olist.Response{Status: 500}, nil
			}
		}
		return upstream(ctx, account, req)
	})
	list, detail := replicasync.JobKind(replica.Orders), replicasync.DetailJobKind(replica.Orders)
	if _, err := jobs.NewQueue(pool).Enqueue(ctx, jobs.Request{Kind: list, AccountID: firstReplicaAccount, IdempotencyKey: list}); err != nil {
		t.Fatal(err)
	}
	runBackoffSteps(t, pool, handlers, list, 2)
	runBackoffSteps(t, pool, handlers, detail, 4)
	if _, err := pool.Exec(ctx, `UPDATE replica.orders
 SET detail_checked_at=statement_timestamp()-$1::interval-olist_id*interval '1 hour'`, replica.Orders.Cadence.DetailRound); err != nil {
		t.Fatal(err)
	}
	fail = true
	calls = nil
	runBackoffSteps(t, pool, handlers, detail, 3)
	if want := []string{"/pedidos/3", "/pedidos/2", "/pedidos/1"}; !slices.Equal(calls, want) {
		t.Fatalf("rolling checks = %v, want %v", calls, want)
	}
	runBackoffSteps(t, pool, handlers, detail, 1)
	if len(calls) != 3 {
		t.Fatalf("refresh retried during row backoff: %v", calls)
	}
	var retryDelay time.Duration
	if err := pool.QueryRow(ctx, `SELECT j.next_run_at-f.retry_at FROM jobs j JOIN replica_row_failures f USING (account_id)
 WHERE j.kind=$1 AND f.resource=$2 AND f.olist_id=3`, detail, replica.Orders.Name).Scan(&retryDelay); err != nil || retryDelay < -time.Second || retryDelay > time.Second {
		t.Fatalf("detail job wake differs from row retry by %v: %v", retryDelay, err)
	}
}

func TestParentWalkSkipsTombstonedCheckpoint(t *testing.T) {
	pool := newOrderReplicaPool(t)
	var calls []string
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		calls = append(calls, req.Path)
		if req.Path == "/crm/assuntos" {
			return &olist.Response{Status: 200, Body: []byte(`{"itens":[{"id":1},{"id":2}],"paginacao":{"limit":100,"offset":0,"total":2}}`)}, nil
		}
		return &olist.Response{Status: 200, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)}, nil
	})
	subjects := replicasync.JobKind(replica.SyncedResource("crm_subjects"))
	actions := replicasync.JobKind(replica.SyncedResource("crm_actions"))
	for _, kind := range []string{subjects, actions} {
		if _, err := jobs.NewQueue(pool).Enqueue(t.Context(), jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
			t.Fatal(err)
		}
		if kind == subjects {
			runBackoffSteps(t, pool, handlers, kind, 2)
		}
	}
	runBackoffSteps(t, pool, handlers, actions, 2)
	if _, err := pool.Exec(t.Context(), `UPDATE replica.crm_subjects SET deleted_at=statement_timestamp() WHERE olist_id=1`); err != nil {
		t.Fatal(err)
	}
	runBackoffSteps(t, pool, handlers, actions, 4)
	if containsCall(calls, "/crm/assuntos/1/acoes") || !containsCall(calls, "/crm/assuntos/2/acoes") {
		t.Fatalf("tombstoned parent not skipped: %v", calls)
	}
}

// A product whose attachments conflict waits alone: its job stays healthy and
// the product that repeats one attachment unchanged loads.
func TestProductAttachmentConflictBacksOffOneRow(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		body := `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
		switch req.Path {
		case "/produtos":
			body = `{"itens":[{"id":1},{"id":2}],"paginacao":{"limit":100,"offset":0,"total":2}}`
		case "/produtos/1":
			body = `{"id":1,"anexos":[{"id":9,"url":"https://example.test/a"},{"id":9,"url":"https://example.test/a"}]}`
		case "/produtos/2":
			body = `{"id":2,"anexos":[{"id":10,"url":"https://example.test/a"},{"id":10,"url":"https://example.test/b"}]}`
		}
		return &olist.Response{Status: 200, Body: []byte(body)}, nil
	})
	kind, detail := replicasync.JobKind(replica.Products), replicasync.DetailJobKind(replica.Products)
	if _, err := jobs.NewQueue(pool).Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	runBackoffSteps(t, pool, handlers, kind, 2)
	// The higher ID goes first, so the failing row is ahead of the other one.
	runBackoffSteps(t, pool, handlers, detail, 2)

	var failed, loaded, attachments int
	var reason string
	if err := pool.QueryRow(ctx, `SELECT olist_id,reason FROM replica_row_failures WHERE resource='products'`).Scan(&failed, &reason); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT (SELECT olist_id FROM replica.products WHERE detail IS NOT NULL),
 (SELECT count(*) FROM replica.product_attachments WHERE deleted_at IS NULL)`).Scan(&loaded, &attachments); err != nil {
		t.Fatal(err)
	}
	if failed != 2 || reason != "invalid detail" || loaded != 1 || attachments != 1 {
		t.Fatalf("failed row %d (%s), loaded row %d, attachments %d", failed, reason, loaded, attachments)
	}
	var state string
	var attempts int
	if err := pool.QueryRow(ctx, `SELECT state,attempts FROM jobs WHERE kind=$1`, detail).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if state != "pending" || attempts != 0 {
		t.Fatalf("detail job: state %s, attempts %d", state, attempts)
	}
}
