//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"slices"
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
	ids    []int
	calls  []string
	list   string
}

func (o *outageOlist) handlers(pool *pgxpool.Pool) map[string]jobs.Handler {
	ids := o.ids
	if ids == nil {
		ids = []int{1, 2, 3, 4, 5, 6}
	}
	const query = "limit=100&offset=0"
	bodies := map[string]string{query: splitOrderListBody(ids...)}
	upstream := splitOrderFetch(nil, bodies)
	return replicasync.Handlers(pool, func(ctx context.Context, account string, req olist.Request) (*olist.Response, error) {
		o.calls = append(o.calls, req.Path)
		switch status := o.status(req.Path); {
		case status >= http.StatusInternalServerError:
			return nil, &telemetry.Failure{Status: status, Detail: "Olist is not available", Cause: telemetry.NewCause("Olist read failed")}
		case status != 0:
			return &olist.Response{Status: status}, nil
		}
		if o.list != "" {
			bodies[query] = o.list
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

// Move the row deadlines by the time that the job waited in the queue.
func advanceOutageWait(t *testing.T, pool *pgxpool.Pool, kind string) time.Duration {
	t.Helper()
	wait := max(0, readOutageJob(t, pool, kind).wait)
	if _, err := pool.Exec(t.Context(), `UPDATE replica_row_failures SET retry_at=retry_at-$1::interval`, wait); err != nil {
		t.Fatal(err)
	}
	return wait
}

func TestOutageDoesNotBlockRollingRefresh(t *testing.T) {
	pool := newOrderReplicaPool(t)
	broken := false
	upstream := &outageOlist{status: func(path string) int {
		if broken && path == "/pedidos/6" {
			return http.StatusInternalServerError
		}
		return 0
	}}
	handlers := upstream.handlers(pool)
	list, detail := enqueueOrderList(t, pool)
	runBackoffSteps(t, pool, handlers, list, 2)
	runBackoffSteps(t, pool, handlers, detail, 7)
	broken = true
	if _, err := pool.Exec(t.Context(), `UPDATE replica.orders SET detail_pending=true WHERE olist_id=6`); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		expireRowBackoff(t, pool, detail)
		runBackoffSteps(t, pool, handlers, detail, 1)
	}
	assertOutageWait(t, pool, detail, time.Minute)
	if _, err := pool.Exec(t.Context(), `UPDATE replica.orders SET detail_checked_at=statement_timestamp()-$1::interval`, replica.Orders.Cadence.DetailRound+time.Hour); err != nil {
		t.Fatal(err)
	}
	advanceOutageWait(t, pool, detail)
	upstream.calls = nil
	runBackoffSteps(t, pool, handlers, detail, 1)
	if len(upstream.calls) != 1 || upstream.calls[0] == "/pedidos/6" || pendingOrders(t, pool) != 1 {
		t.Fatalf("rolling refresh did not check a healthy order: calls %v", upstream.calls)
	}
}

func TestOutageBackoffDoesNotRevisitLowIDsFirst(t *testing.T) {
	pool := newOrderReplicaPool(t)
	var ids []int
	broken := map[string]bool{}
	for id := 1; id <= 30; id++ {
		ids = append(ids, id)
		if id <= 15 || id >= 28 {
			broken[fmt.Sprintf("/pedidos/%d", id)] = true
		}
	}
	upstream := &outageOlist{ids: ids, status: func(path string) int {
		if broken[path] {
			return http.StatusInternalServerError
		}
		return 0
	}}
	handlers := upstream.handlers(pool)
	list, detail := enqueueOrderList(t, pool)
	runBackoffSteps(t, pool, handlers, list, 2)
	var elapsed time.Duration
	for range 15 {
		runBackoffSteps(t, pool, handlers, detail, 1)
		elapsed += advanceOutageWait(t, pool, detail)
	}
	if pending := pendingOrders(t, pool); pending != len(broken) || elapsed > time.Minute {
		t.Fatalf("healthy orders did not load within one outage wait: %d pending, %v wait, calls %v", pending, elapsed, upstream.calls)
	}
}

func TestOutageCountClearsOnRefusalOrNoRead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reads int
	}{
		{"403 response", 1},
		{"no reads", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := newOrderReplicaPool(t)
			status := http.StatusInternalServerError
			upstream := &outageOlist{status: func(path string) int {
				if strings.HasPrefix(path, "/pedidos/") {
					return status
				}
				return 0
			}}
			handlers := upstream.handlers(pool)
			list, detail := enqueueOrderList(t, pool)
			runBackoffSteps(t, pool, handlers, list, 2)
			runBackoffSteps(t, pool, handlers, detail, 3)
			assertOutageWait(t, pool, detail, time.Minute)
			status = http.StatusForbidden
			if tc.reads == 0 {
				if _, err := pool.Exec(t.Context(), `UPDATE replica.orders
 SET detail=list_item,detail_pending=false,detail_checked_at=statement_timestamp()`); err != nil {
					t.Fatal(err)
				}
			}
			upstream.calls = nil
			runBackoffSteps(t, pool, handlers, detail, 1)
			if len(upstream.calls) != tc.reads {
				t.Fatalf("unexpected requests: %v", upstream.calls)
			}
			assertOutageCleared(t, pool, detail)
		})
	}
}

func TestOutageBacksOffTheListJob(t *testing.T) {
	pool := newOrderReplicaPool(t)
	down := true
	upstream := &outageOlist{status: func(string) int {
		if down {
			return http.StatusInternalServerError
		}
		return 0
	}}
	handlers := upstream.handlers(pool)
	list, _ := enqueueOrderList(t, pool)
	// The first lease starts the cycle with no request.
	driveMap(t, t.Context(), jobs.NewQueue(pool), map[string]jobs.Handler{list: handlers[list]}, 1, nil)
	step := func() {
		t.Helper()
		if _, err := pool.Exec(t.Context(), `UPDATE jobs SET next_run_at=statement_timestamp() WHERE kind=$1`, list); err != nil {
			t.Fatal(err)
		}
		driveMap(t, t.Context(), jobs.NewQueue(pool), map[string]jobs.Handler{list: handlers[list]}, 1, nil)
	}
	for attempt := range 2 {
		step()
		if job := readOutageJob(t, pool, list); job.attempts != attempt+1 || job.wait > time.Minute/2 {
			t.Fatalf("failure %d is not a normal retry: %+v", attempt+1, job)
		}
	}
	// More probes than the runner allows attempts: the job never dies.
	for _, limit := range []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		16 * time.Minute, 30 * time.Minute, 30 * time.Minute} {
		step()
		assertOutageWait(t, pool, list, limit)
	}
	down = false
	step()
	var orders int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.orders`).Scan(&orders); err != nil || orders != 6 {
		t.Fatalf("no recovery: %d orders %v, job %+v", orders, err, readOutageJob(t, pool, list))
	}
	assertOutageCleared(t, pool, list)
}

func assertOutageCleared(t *testing.T, pool *pgxpool.Pool, kind string) {
	t.Helper()
	var stored bool
	if err := pool.QueryRow(t.Context(), `SELECT checkpoint ? 'Outage' FROM jobs WHERE kind=$1`, kind).Scan(&stored); err != nil || stored {
		t.Fatalf("the checkpoint keeps the outage after recovery: %t %v", stored, err)
	}
}

func TestOutageStopsTheConfirmationOfMissingRecords(t *testing.T) {
	pool := newOrderReplicaPool(t)
	recovered := false
	upstream := &outageOlist{status: func(path string) int {
		switch path {
		case "/pedidos/1", "/pedidos/2", "/pedidos/3":
			if !recovered {
				return http.StatusInternalServerError
			}
		case "/pedidos/4", "/pedidos/5", "/pedidos/6":
			return http.StatusNotFound
		}
		return 0
	}}
	handlers := upstream.handlers(pool)
	list := startOutageConfirmation(t, pool, upstream, handlers)
	runBackoffSteps(t, pool, handlers, list, 1)
	assertOutageWait(t, pool, list, time.Minute)
	assertOutageCoverage(t, pool)
	if reads := len(upstream.calls); reads != 3 {
		t.Fatalf("outage did not stop confirmation after 3 reads: %v", upstream.calls)
	}

	// After the wait the check goes on with the higher IDs and publishes. The
	// orders without an answer get no tombstone.
	upstream.calls = nil
	runBackoffSteps(t, pool, handlers, list, 1)
	if stage := splitCheckpoint(t, t.Context(), pool, firstReplicaAccount, list).Stage; stage != "" || len(upstream.calls) != 3 {
		t.Fatalf("checks after the outage did not reach the later orders and publish: %v, stage %q", upstream.calls, stage)
	}
	assertOutageDeletes(t, pool, 3)

	// The next sweep checks the orders without an answer again.
	recovered = true
	upstream.calls = nil
	if _, err := pool.Exec(t.Context(), `UPDATE jobs SET checkpoint=checkpoint-'LastFull' WHERE kind=$1`, list); err != nil {
		t.Fatal(err)
	}
	runBackoffSteps(t, pool, handlers, list, 3)
	if !slices.Equal(upstream.calls, []string{"/pedidos", "/pedidos/1", "/pedidos/2", "/pedidos/3"}) {
		t.Fatalf("the next sweep did not check the orders without an answer: %v", upstream.calls)
	}
	assertOutageDeletes(t, pool, 3)
	assertListedOrders(t, pool, 1, 2, 3)
	assertOutageCleared(t, pool, list)
}

// A candidate whose detail check never gives an answer does not hold the list.
// The sweep publishes without a tombstone, and the next sweep checks again.
func TestConfirmationPublishesWithoutAnAnswer(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			pool := newOrderReplicaPool(t)
			answer := status
			upstream := &outageOlist{status: func(path string) int {
				if path == "/pedidos/1" {
					return answer
				}
				return 0
			}}
			handlers := upstream.handlers(pool)
			list := startOutageConfirmation(t, pool, upstream, handlers)
			for leases := 0; splitCheckpoint(t, t.Context(), pool, firstReplicaAccount, list).Stage != ""; leases++ {
				if leases == 3 {
					t.Fatalf("sweep did not publish: calls %v", upstream.calls)
				}
				expireRowBackoff(t, pool, list)
				runBackoffSteps(t, pool, handlers, list, 1)
			}
			if calls := strings.Join(upstream.calls, " "); strings.Count(calls, "/pedidos/1") != 1 {
				t.Fatalf("one sweep checked order 1 more than once: %v", upstream.calls)
			}
			assertOutageDeletes(t, pool, 0)
			assertListedOrders(t, pool, 2, 3, 4, 5, 6)

			answer = 0
			upstream.calls = nil
			if _, err := pool.Exec(t.Context(), `UPDATE jobs SET checkpoint=checkpoint-'LastFull' WHERE kind=$1`, list); err != nil {
				t.Fatal(err)
			}
			runBackoffSteps(t, pool, handlers, list, 3)
			if !slices.Contains(upstream.calls, "/pedidos/1") {
				t.Fatalf("the next sweep did not check order 1 again: %v", upstream.calls)
			}
			// Orders 2 to 6 are first misses again in this sweep.
			assertOutageDeletes(t, pool, 0)
			assertListedOrders(t, pool, 1)
		})
	}
}

// assertListedOrders checks the IDs of the published order list.
func assertListedOrders(t *testing.T, pool *pgxpool.Pool, want ...int64) {
	t.Helper()
	var listed []int64
	if err := pool.QueryRow(t.Context(), `SELECT COALESCE(array_agg(olist_id ORDER BY olist_id),'{}') FROM replica.list_items
 WHERE account_id=$1 AND table_name='orders'`, firstReplicaAccount).Scan(&listed); err != nil || !slices.Equal(listed, want) {
		t.Fatalf("published orders = %v, want %v: %v", listed, want, err)
	}
}

func startOutageConfirmation(t *testing.T, pool *pgxpool.Pool, upstream *outageOlist, handlers map[string]jobs.Handler) string {
	t.Helper()
	list, _ := enqueueOrderList(t, pool)
	runBackoffSteps(t, pool, handlers, list, 2)
	upstream.list = splitEmptyOrderListBody
	for range 2 {
		if _, err := pool.Exec(t.Context(), `UPDATE jobs SET checkpoint=checkpoint-'LastFull' WHERE kind=$1`, list); err != nil {
			t.Fatal(err)
		}
		runBackoffSteps(t, pool, handlers, list, 2)
	}
	upstream.calls = nil
	return list
}

func assertOutageDeletes(t *testing.T, pool *pgxpool.Pool, want int) {
	t.Helper()
	var deleted int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.orders WHERE deleted_at IS NOT NULL`).Scan(&deleted); err != nil || deleted != want {
		t.Fatalf("confirmation deleted %d orders, want %d: %v", deleted, want, err)
	}
}

func assertOutageCoverage(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var lastError *string
	if err := pool.QueryRow(t.Context(), `SELECT last_error FROM replica_coverage WHERE account_id=$1 AND resource='orders'`,
		firstReplicaAccount).Scan(&lastError); err != nil || lastError == nil || *lastError == "" {
		t.Errorf("coverage does not report the outage: %v", err)
	}
}
