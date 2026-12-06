//go:build integration

package integration

import (
	"context"
	"net/http"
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
	handlers := syncTestHandlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		calls = append(calls, req.Path)
		if req.Path == "/pedidos" {
			return answer(splitOrderListBody(1, 2, 3)), nil
		}
		if req.Path == "/pedidos/3" && fail {
			return &olist.Response{Status: 500}, nil
		}
		id := strings.TrimPrefix(req.Path, "/pedidos/")
		return answer(splitOrderDetailBody(id)), nil
	})
	kind := replicasync.JobKind(replica.Orders)
	detail := replicasync.DetailJobKind(replica.Orders)
	enqueueSync(t, pool, replica.Orders, firstReplicaAccount)
	runBackoffSteps(t, pool, handlers, kind, 2)
	runBackoffSteps(t, pool, handlers, detail, 7)
	if pending := pendingOrders(t, pool); pending != 1 {
		t.Fatalf("want one pending detail, got %d; calls %v", pending, calls)
	}
	if !queryValue[bool](t, pool, `SELECT initial_load_done FROM replica_coverage WHERE account_id=$1 AND resource='orders'`, firstReplicaAccount) {
		t.Fatal("initial load is not done")
	}
	counts := must1(storage.New(pool, nil).ReplicaCounts(ctx))(t)
	found := false
	for _, count := range counts {
		if count.AccountID == firstReplicaAccount && count.Resource == "orders" {
			found = count.Backoff == 1
		}
	}
	if !found {
		t.Fatalf("backoff count missing: %+v", counts)
	}
	backoff := func() (count int, delay time.Duration) {
		t.Helper()
		must(t, pool.QueryRow(ctx, `SELECT failure_count, retry_at-statement_timestamp() FROM replica_row_failures
 WHERE resource='orders' AND olist_id=3`).Scan(&count, &delay))
		return count, delay
	}
	count, firstDelay := backoff()
	if count != 1 || firstDelay <= 0 {
		t.Fatalf("first backoff: %d %v", count, firstDelay)
	}
	expireRowBackoff(t, pool, detail)
	runBackoffSteps(t, pool, handlers, detail, 1)
	if count, secondDelay := backoff(); count != 2 || secondDelay <= firstDelay {
		t.Fatalf("second backoff: %d %v, first %v", count, secondDelay, firstDelay)
	}
	fail = false
	expireRowBackoff(t, pool, detail)
	runBackoffSteps(t, pool, handlers, detail, 1)
	if left := queryValue[int](t, pool, `SELECT count(*) FROM replica_row_failures WHERE resource='orders'`); left != 0 {
		t.Fatalf("failure state after success: %d", left)
	}
}

// Only a failure that belongs to the row puts it in backoff. A refusal, a wait
// for the budget and a database failure stay with the job.
func TestDetailFailureClasses(t *testing.T) {
	for _, tc := range []struct {
		name, body, setup, reason string
		status, attempts          int
		err                       error
		jobError                  string
		// The job runs again after waits, within -10s and +1m.
		waits time.Duration
	}{
		{name: "invalid detail", body: `[]`, reason: "invalid detail"},
		{name: "value the database refuses", body: `{"id":1,"numeroPedido":1,"valorTotalPedido":"fictional"}`, reason: "store rejection"},
		{name: "database failure", body: splitOrderDetailBody("1"), attempts: 1, jobError: "handler failed", setup: `CREATE FUNCTION refuse_detail() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN RAISE EXCEPTION 'fictional database failure'; END $$;
 CREATE TRIGGER refuse_detail BEFORE UPDATE ON replica.orders FOR EACH ROW EXECUTE FUNCTION refuse_detail()`},
		{name: "refused resource", status: http.StatusForbidden, attempts: 1, jobError: "Olist resource not available for account",
			waits: jobs.ResourceProbeInterval},
		{name: "budget wait", err: &jobs.Deferral{}, waits: 15 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := newOrderReplicaPool(t)
			handlers := syncTestHandlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
				switch {
				case req.Path == "/pedidos":
					return answer(splitOrderListBody(1)), nil
				case tc.status != 0:
					return &olist.Response{Status: tc.status}, nil
				}
				return answer(tc.body), tc.err
			})
			enqueueSync(t, pool, replica.Orders, firstReplicaAccount)
			runBackoffSteps(t, pool, handlers, replicasync.JobKind(replica.Orders), 2)
			if tc.setup != "" {
				execSQL(t, pool, tc.setup)
			}
			runBackoffSteps(t, pool, handlers, replicasync.DetailJobKind(replica.Orders), 1)
			reason := queryValue[string](t, pool, `SELECT COALESCE(string_agg(reason,','),'') FROM replica_row_failures`)
			if reason != tc.reason || pendingOrders(t, pool) != 1 {
				t.Fatalf("row failure %q, want %q; pending %d", reason, tc.reason, pendingOrders(t, pool))
			}
			var attempts int
			var jobError string
			var wait time.Duration
			must(t, pool.QueryRow(t.Context(), `SELECT attempts,last_error,next_run_at-statement_timestamp() FROM jobs WHERE kind=$1`,
				replicasync.DetailJobKind(replica.Orders)).Scan(&attempts, &jobError, &wait))
			if attempts != tc.attempts || jobError != tc.jobError || wait < tc.waits-10*time.Second || wait > tc.waits+time.Minute {
				t.Fatalf("job: %d attempts, error %q, waits %v", attempts, jobError, wait)
			}
		})
	}
}

// expireRowBackoff makes every row that waits in backoff due again, and wakes
// the detail job that sleeps until then.
func expireRowBackoff(t *testing.T, pool *pgxpool.Pool, detailKind string) {
	t.Helper()
	execSQL(t, pool, `UPDATE replica_row_failures SET retry_at=statement_timestamp()-interval '1 second'`)
	execSQL(t, pool, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE kind=$1`, detailKind)
}

func runBackoffSteps(t *testing.T, pool *pgxpool.Pool, handlers map[string]jobs.Handler, kind string, n int) {
	t.Helper()
	for range n {
		execSQL(t, pool, `UPDATE jobs SET next_run_at=statement_timestamp()-interval '1 second',state='pending',attempts=0 WHERE kind=$1 AND state<>'running'`, kind)
		driveMap(t, t.Context(), jobs.NewQueue(pool), map[string]jobs.Handler{kind: handlers[kind]}, 1, nil)
	}
}
