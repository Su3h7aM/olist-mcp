//go:build integration

package integration

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// outageOlist overrides selected reads from the order fixture.
type outageOlist struct {
	status func(path string) int
	calls  []string
}

func (o *outageOlist) handlers(pool *pgxpool.Pool) map[string]jobs.Handler {
	const query = "limit=100&offset=0"
	bodies := map[string]string{query: splitOrderListBody(1, 2, 3, 4, 5, 6)}
	upstream := splitOrderFetch(nil, bodies)
	return replicasync.Handlers(pool, func(ctx context.Context, account string, req olist.Request) (*olist.Response, error) {
		o.calls = append(o.calls, req.Path)
		switch status := o.status(req.Path); {
		case status >= http.StatusInternalServerError:
			return nil, &telemetry.Failure{Status: status, Detail: "Olist is not available", Cause: telemetry.NewCause("Olist read failed")}
		case status != 0:
			return &olist.Response{Status: status}, nil
		}
		return upstream(ctx, account, req)
	})
}

type outageJob struct {
	state    string
	attempts int
	wait     time.Duration
}

func readOutageJob(t *testing.T, pool *pgxpool.Pool, kind string) (job outageJob) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `SELECT state,attempts,ready_at-statement_timestamp() FROM jobs WHERE kind=$1`, kind).
		Scan(&job.state, &job.attempts, &job.wait); err != nil {
		t.Fatal(err)
	}
	return job
}

// assertOutageWait checks that the whole job waits between half of limit and
// limit, with a margin for the time since its commit.
func assertOutageWait(t *testing.T, pool *pgxpool.Pool, kind string, limit time.Duration) {
	t.Helper()
	job := readOutageJob(t, pool, kind)
	if job.state != "pending" || job.attempts != 0 || job.wait < limit/2-10*time.Second || job.wait > limit {
		t.Fatalf("job %s does not wait up to %v: %+v", kind, limit, job)
	}
}

func rowFailures(t *testing.T, pool *pgxpool.Pool) (rows, highest int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `SELECT count(*),COALESCE(max(failure_count),0) FROM replica_row_failures`).
		Scan(&rows, &highest); err != nil {
		t.Fatal(err)
	}
	return rows, highest
}

func pendingOrders(t *testing.T, pool *pgxpool.Pool) (pending int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.orders WHERE detail_pending`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	return pending
}

func enqueueOrderList(t *testing.T, pool *pgxpool.Pool) (list, detail string) {
	t.Helper()
	list, detail = replicasync.JobKind(replica.Orders), replicasync.DetailJobKind(replica.Orders)
	if _, err := jobs.NewQueue(pool).Enqueue(t.Context(), jobs.Request{Kind: list, AccountID: firstReplicaAccount, IdempotencyKey: list}); err != nil {
		t.Fatal(err)
	}
	return list, detail
}

func TestOutageBacksOffTheDetailJob(t *testing.T) {
	pool := newOrderReplicaPool(t)
	down := true
	upstream := &outageOlist{status: func(path string) int {
		if down && strings.HasPrefix(path, "/pedidos/") {
			return http.StatusInternalServerError
		}
		return 0
	}}
	handlers := upstream.handlers(pool)
	list, detail := enqueueOrderList(t, pool)
	runBackoffSteps(t, pool, handlers, list, 2)
	upstream.calls = nil

	// The job runs again at once while the failures can be bad rows.
	driveMap(t, t.Context(), jobs.NewQueue(pool), map[string]jobs.Handler{detail: handlers[detail]}, 3, nil)
	assertOutageWait(t, pool, detail, time.Minute)
	if rows, highest := rowFailures(t, pool); len(upstream.calls) != 3 || rows != 3 || highest != 1 {
		t.Fatalf("outage start: calls %v, %d row failures up to %d", upstream.calls, rows, highest)
	}

	// Each failed read records a row failure and doubles the job wait.
	for i, limit := range []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute} {
		upstream.calls = nil
		runBackoffSteps(t, pool, handlers, detail, 1)
		assertOutageWait(t, pool, detail, limit)
		if rows, highest := rowFailures(t, pool); len(upstream.calls) != 1 || rows != 4+i || highest != 1 {
			t.Fatalf("outage retry: calls %v, %d row failures up to %d", upstream.calls, rows, highest)
		}
	}
	var lastError string
	if err := pool.QueryRow(t.Context(), `SELECT last_error FROM replica_coverage WHERE account_id=$1 AND resource='orders'`,
		firstReplicaAccount).Scan(&lastError); err != nil || lastError == "" {
		t.Fatalf("coverage does not report the outage: %q %v", lastError, err)
	}

	down = false
	expireRowBackoff(t, pool, detail)
	runBackoffSteps(t, pool, handlers, detail, 6)
	if rows, _ := rowFailures(t, pool); rows != 0 || pendingOrders(t, pool) != 0 {
		t.Fatalf("no recovery: %d row failures, %d pending", rows, pendingOrders(t, pool))
	}

	// A served request resets the outage: the next failure is a row failure.
	down = true
	if _, err := pool.Exec(t.Context(), `UPDATE replica.orders SET detail_pending=true WHERE olist_id=1`); err != nil {
		t.Fatal(err)
	}
	runBackoffSteps(t, pool, handlers, detail, 1)
	if rows, _ := rowFailures(t, pool); rows != 1 || readOutageJob(t, pool, detail).wait > 0 {
		t.Fatalf("the count did not reset: %d row failures, job %+v", rows, readOutageJob(t, pool, detail))
	}
}
