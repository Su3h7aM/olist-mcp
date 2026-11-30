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

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/jackc/pgx/v5/pgxpool"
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

// staleDemand runs a client demand as if the list went stale: the clock jumps
// past the interval and the post-completion gap for the demand call, then
// returns. The pull writes database time, so the leases that follow stay
// naturally due without chaining a demand before every lease.
func staleDemand(t *testing.T, ctx context.Context, pool *pgxpool.Pool, clock *testClock, resource replica.Resource, jump time.Duration) {
	t.Helper()
	clock.Add(jump)
	if _, err := replicasync.RequestList(ctx, pool, firstReplicaAccount, resource, clock.Now); err != nil {
		t.Fatal(err)
	}
	clock.Add(-jump)
}

// driveMap runs one runner with the production handler set until count leases
// complete, recording each claimed kind. Every run is naturally due: the
// test either starts its clock behind the database clock or pulls a job
// forward with a demand, never by editing the schedule.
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

// A detail stage that outlasts the list interval does not hold the next list
// start: the clock moves past the interval, a demand pulls the list forward,
// and the list refreshes while every detail stays pending.
// waitDetailDrained waits until the detail job of a resource truly drained,
// in one database snapshot: the job row is healthy and pending with its next
// run more than a minute out, no lease of it runs, and the replica holds no
// unfinished detail work for the resource. A bare future timestamp is not
// enough: a dead job stays future-dated, and the last store of a cohort
// commits before the job reschedules. Callers wait for the list first and
// then drain here, instead of reading detail state while the detail job still
// runs. A timeout fails the test, never passes it.
func waitDetailDrained(t *testing.T, ctx context.Context, pool *pgxpool.Pool, account string, resource replica.Resource) {
	t.Helper()
	kind := replicasync.DetailJobKind(resource)
	if kind == "" {
		return
	}
	pending := "true"
	if resource.HasDetailStage() {
		// Only a resource with a detail store keeps unfinished detail
		// rows. Reference lists without one have no detail_pending
		// column, so the predicate below would only error.
		pending = `NOT EXISTS (SELECT 1 FROM ` + resource.Table() + `
 WHERE account_id=$1 AND deleted_at IS NULL AND missed_scans=0 AND ` + replica.PendingListDetail + `)`
	}
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for deadline.Err() == nil {
		var drained bool
		err := pool.QueryRow(deadline, `SELECT EXISTS (SELECT 1 FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2 AND state='pending'
 AND next_run_at > statement_timestamp()+interval '1 minute')
 AND `+pending, account, kind).Scan(&drained)
		if err == nil && drained {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("detail job %s did not drain for %s", kind, account)
}

func TestSplitListRefreshesDuringLongDetailLoad(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond).Add(-30 * time.Minute)}
	queue := jobs.NewQueue(pool)
	handlers := replicasync.HandlersWithClock(pool, splitOrderFetch(nil, map[string]string{
		"limit=100&offset=0": splitOrderListBody(11, 22, 33),
	}), clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	observed, done := splitCoverage(t, ctx, pool, firstReplicaAccount, "orders")
	if observed.IsZero() || done || splitDetailPending(t, ctx, pool, firstReplicaAccount) != 3 {
		t.Fatalf("after first list: observed %v, done %v", observed, done)
	}
	// The detail load runs long: the observation ages past the interval and
	// past the post-completion gap, so a demand may pull the list again. The
	// clock returns most of the way, so the refresh still starts after the
	// first observation and the later leases stay naturally due.
	clock.Add(50 * time.Minute)
	if _, err := replicasync.RequestList(ctx, pool, firstReplicaAccount, replica.Orders, clock.Now); err != nil {
		t.Fatal(err)
	}
	clock.Add(-40 * time.Minute)
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	refreshed, done := splitCoverage(t, ctx, pool, firstReplicaAccount, "orders")
	if !refreshed.After(observed) || done || splitDetailPending(t, ctx, pool, firstReplicaAccount) != 3 {
		t.Fatalf("after refresh: observed %v after %v, done %v", refreshed, observed, done)
	}
	reader, err := query.NewTypedReaderWithClock(ctx, pool, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	credential := &policy.Credential{ID: "reader", Accounts: map[string]map[catalog.Scope]policy.Grant{
		"first": {catalog.ParseScope("orders:read"): nil},
	}}
	page, err := reader.Read(ctx, credential, json.RawMessage(`{"entity":"orders","accounts":["first"],"fields":["id"]}`), query.ReadActions{
		Resolve: func(context.Context, string) (string, error) { return firstReplicaAccount, nil },
	})
	if err != nil || len(page.Rows) != 3 {
		t.Fatalf("list-only read during detail load = %+v, err = %v", page, err)
	}
}

// A demand with a fresh list and pending details wakes the detail job, not
// the list: the client waits for details, so the list keeps its gap while
// the detail job runs next.
func TestSplitDemandWakesDetailNotList(t *testing.T) {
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
	if splitDetailPending(t, ctx, pool, firstReplicaAccount) != 3 {
		t.Fatal("list did not store pending details")
	}
	detailKind := replicasync.DetailJobKind(replica.Orders)
	delay, err := replicasync.RequestList(ctx, pool, firstReplicaAccount, replica.Orders, clock.Now)
	if err != nil {
		t.Fatal(err)
	}
	if next := splitNextRun(t, ctx, pool, firstReplicaAccount, detailKind); next.After(clock.Now().Add(time.Minute)) {
		t.Fatalf("detail run not pulled forward: next %v, retry delay %v", next, delay)
	}
	// The list keeps its post-completion gap: the demand must not move its
	// start earlier than half the interval after the last completion.
	if next := splitNextRun(t, ctx, pool, firstReplicaAccount, listKind); !next.After(clock.Now().Add(7 * time.Minute)) {
		t.Fatalf("demand pulled the list into its gap: next %v", next)
	}
}

// A restart in the middle of both jobs repeats no completed work: the second
// runner takes over both jobs, the list does not refetch, and a loaded
// detail is not loaded again.
// A child-list sweep with no eligible parent makes no Olist request, so it
// must not clear an authorization error: only a successful read from Olist
// proves that authorization works again.
func TestSplitChildSweepKeepsAuthError(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	resource := replica.SyncedResource("crm_actions")
	if resource.Name == "" {
		t.Fatal("the crm_actions resource is not registered")
	}
	listKind := replicasync.JobKind(resource)
	var calls int
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		calls++
		return nil, fmt.Errorf("unexpected sync request %q with no eligible parent", req.Path)
	}, clock.Now)
	if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,last_error) VALUES ($1,$2,$3)`,
		firstReplicaAccount, resource.Name, replica.CoverageAuthorizationRequired); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	// The start plus the parent walk that finds no parent.
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	if calls != 0 {
		t.Fatalf("child sweep with no parent made %d Olist requests", calls)
	}
	var got string
	var done bool
	if err := pool.QueryRow(ctx, `SELECT COALESCE(last_error,''),COALESCE(initial_load_done,false) FROM replica_coverage
 WHERE account_id=$1 AND resource=$2`, firstReplicaAccount, resource.Name).Scan(&got, &done); err != nil || got != replica.CoverageAuthorizationRequired {
		t.Fatalf("coverage error = %q, done = %t, want the authorization error kept: %v", got, done, err)
	}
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
	// Restart with both jobs scheduled: time passes so the demand may pull
	// the stale list again. A new runner takes both, the detail worker runs
	// after the last restart, and neither refetches.
	lists, details = 0, 0
	staleDemand(t, ctx, pool, clock, replica.Orders, 16*time.Minute)
	driveMap(t, ctx, queue, handlers, 3, nil)
	if details != 0 {
		t.Fatalf("restarted run refetched details: %d", details)
	}
	if _, done := splitCoverage(t, ctx, pool, firstReplicaAccount, "orders"); !done {
		t.Fatal("initial load did not stay done after restart")
	}
}

// A full sweep schedules its next run in the future and keeps its generation
// current, so the next run is incremental: the readiness check runs after
// the sweep publishes, not before.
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
	if !next.After(clock.Now().Add(time.Minute)) {
		t.Fatalf("full sweep did not schedule its next run in the future: next %v", next)
	}
	// Time passes so the demand may pull the stale list again.
	staleDemand(t, ctx, pool, clock, replica.Orders, 16*time.Minute)
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 1, nil)
	if sweep := splitCheckpoint(t, ctx, pool, firstReplicaAccount, listKind).Sweep; sweep != 0 {
		t.Fatalf("next orders run is not incremental: sweep %d", sweep)
	}
}

const splitInvoiceListBody = `{"itens":[{"id":7,"numero":"007","tipo":"S","situacao":6,"dataEmissao":"2026-11-28","dataPrevista":"0000-00-00","valor":23.456,"cliente":{"id":33,"nome":"Customer"},"origem":{"tipo":"venda","id":"800"},"itens":[{"idItem":55,"idProduto":22,"quantidade":1.125}]}],"paginacao":{"limit":100,"offset":0,"total":1}}`

const splitInvoiceDetailBody = `{"id":7,"numero":"007","observacoes":"Checked","valorIcms":2.345,"idFormaEnvio":14,"dataInclusao":"2026-11-28T12:00:00-03:00","itens":[{"idItem":55,"idProduto":22,"quantidade":1.125},{"idItem":null,"descricao":"Missing item ID","quantidade":0.5}],"marcadores":[{"descricao":"Summary","cor":"blue"}],"parcelas":[{"dias":7,"data":"2026-12-05","valor":12.375,"idFormaPagamento":"74","idMeioPagamento":"75"}],"pagamentosIntegrados":[{"valor":11.081,"tipoPagamento":3,"codigoBandeira":4}]}`

// An invoice sweep schedules its next run in the future: a full sweep never
// reports itself as stale.
func TestSplitInvoiceSweepSchedulesItsNextRun(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path != "/notas" {
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceListBody)}, nil
	}, clock.Now)
	resource := replica.SyncedResource("invoices")
	listKind := replicasync.JobKind(resource)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	next := splitNextRun(t, ctx, pool, firstReplicaAccount, listKind)
	if !next.After(clock.Now().Add(time.Minute)) {
		t.Fatalf("invoice sweep did not schedule its next run in the future: next %v", next)
	}
}

// The rolling detail sweep closes a full batch instead of draining nothing
// on a past deadline: with more eligible rows than one batch, a second
// cohort refreshes the rest.
func TestSplitRollingRefreshClosesBatches(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond).Add(-140 * time.Minute)}
	queue := jobs.NewQueue(pool)
	ids := make([]int, 0, 21)
	for id := 1; id <= 21; id++ {
		ids = append(ids, id)
	}
	handlers := replicasync.HandlersWithClock(pool, splitOrderFetch(nil, map[string]string{
		"limit=100&offset=0": splitOrderListBody(ids...),
	}), clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	detailKind := replicasync.DetailJobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	// The first load stores every detail one lease at a time.
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 21, nil)
	if left := splitDetailPending(t, ctx, pool, firstReplicaAccount); left != 0 {
		t.Fatalf("first load left %d details pending", left)
	}
	// One drain recomputes the load state; the rows age into rolling
	// refresh candidates from here.
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 1, nil)
	if _, err := pool.Exec(ctx, `UPDATE replica.orders SET detail_checked_at = statement_timestamp() - interval '2 hours'
 WHERE account_id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	marker := time.Now().UTC()
	// The first cohort freezes and fills its batch of twenty.
	clock.Add(70 * time.Minute)
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 21, nil)
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 1, nil)
	// The batch closes instead of draining on a past deadline: the cutoff
	// and the count are gone, the clock advanced to the cohort start.
	saved := splitCheckpoint(t, ctx, pool, firstReplicaAccount, detailKind)
	if !saved.RefreshBefore.IsZero() || saved.Refreshed != 0 || saved.LastRefresh.IsZero() {
		t.Fatalf("batch did not close: cutoff %v refreshed %d clock %v", saved.RefreshBefore, saved.Refreshed, saved.LastRefresh)
	}
	// The second cohort refreshes the leftover row once its interval elapses.
	clock.Add(70 * time.Minute)
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 2, nil)
	var stale int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.orders
 WHERE account_id=$1 AND detail_checked_at IS NOT NULL AND detail_checked_at <= $2`, firstReplicaAccount, marker).Scan(&stale); err != nil {
		t.Fatal(err)
	}
	if stale != 0 {
		t.Fatalf("second cohort left %d rows unrefreshed", stale)
	}
}

// A checkpoint from the single-job sync moves its detail progress to the new
// detail job before that job can run: the pending marker read runs once, and
// the stored detail is not fetched again.
func TestSplitLegacyDetailProgressMovesToDetailJob(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var details, markers, items int
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/notas":
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceListBody)}, nil
		case "/notas/7":
			details++
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceDetailBody)}, nil
		case "/notas/7/marcadores":
			markers++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`[{"descricao":"Reviewed"}]`)}, nil
		case "/notas/7/itens/55":
			items++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":55,"valorUnitario":20.85,"tipo":"P","icms":{"valorImposto":0.123}}`)}, nil
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
	}, clock.Now)
	resource := replica.SyncedResource("invoices")
	listKind := replicasync.JobKind(resource)
	detailKind := replicasync.DetailJobKind(resource)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 1, nil)
	if details != 1 {
		t.Fatalf("setup stored no invoice detail: details %d", details)
	}
	// The legacy single-job checkpoint held the list cursor with its detail
	// progress; the new detail job never existed.
	var raw json.RawMessage
	if err := pool.QueryRow(ctx, `SELECT checkpoint FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var legacy map[string]any
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy["Stage"] = "detail"
	legacyBody, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=$3
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, listKind, legacyBody); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM jobs WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind); err != nil {
		t.Fatal(err)
	}
	// The upgrade closes the list side and carries the detail progress over
	// in the same transaction. Time passes so the demand may pull the stale
	// list again.
	staleDemand(t, ctx, pool, clock, resource, 16*time.Minute)
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 1, nil)
	if saved := splitCheckpoint(t, ctx, pool, firstReplicaAccount, detailKind); saved.Related == nil {
		t.Fatal("legacy related reads did not move to the detail job")
	}
	// The detail worker runs after the last restart: the marker read runs
	// once, the stored detail is not fetched again.
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 3, nil)
	if markers != 1 || items != 1 || details != 1 {
		t.Fatalf("related reads did not run once: markers %d items %d details %d", markers, items, details)
	}
}

// A detail 404 between list pages does not suppress the sweep miss: the row
// still reaches its tombstone after two complete misses.
func TestSplitDetailMissDoesNotSuppressListMiss(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var missing bool
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path == "/pedidos" {
			if missing {
				return &olist.Response{Status: http.StatusOK, Body: []byte(splitEmptyOrderListBody)}, nil
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitOrderListBody(42))}, nil
		}
		if req.Path == "/pedidos/42" {
			return &olist.Response{Status: http.StatusNotFound}, nil
		}
		return nil, fmt.Errorf("unexpected path %q", req.Path)
	}, clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	detailKind := replicasync.DetailJobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	single := map[string]jobs.Handler{listKind: handlers[listKind]}
	detail := map[string]jobs.Handler{detailKind: handlers[detailKind]}
	demand := func() {
		t.Helper()
		if _, err := replicasync.RequestList(ctx, pool, firstReplicaAccount, replica.Orders, clock.Now); err != nil {
			t.Fatal(err)
		}
	}
	// The first sweep lists the row.
	driveMap(t, ctx, queue, single, 2, nil)
	// The second sweep misses the row, with its 404 detail observation
	// between the sweep start and its pages: the negative observation must
	// not suppress the list miss.
	missing = true
	clock.Add(25 * time.Hour)
	demand()
	driveMap(t, ctx, queue, single, 1, nil)
	driveMap(t, ctx, queue, detail, 1, nil)
	demand()
	driveMap(t, ctx, queue, single, 1, nil)
	// The third sweep misses the row again: two complete misses tombstone it.
	clock.Add(25 * time.Hour)
	demand()
	driveMap(t, ctx, queue, single, 1, nil)
	demand()
	driveMap(t, ctx, queue, single, 1, nil)
	var missed int
	var deleted bool
	if err := pool.QueryRow(ctx, `SELECT missed_scans, deleted_at IS NOT NULL FROM replica.orders
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&missed, &deleted); err != nil {
		t.Fatal(err)
	}
	if missed != 2 || !deleted {
		t.Fatalf("row 42 missed %d tombstone %v", missed, deleted)
	}
}

// The first list of a parent walk completes only at publication: a finished
// parent collection never marks the initial load done early.
func TestSplitFirstListCompletesOnlyAtPublication(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	page := func(items string, total int) string {
		return fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, items, total)
	}
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/crm/assuntos":
			return &olist.Response{Status: http.StatusOK, Body: []byte(page(`{"id":42,"assunto":"Renewal","totalAcoes":2},{"id":43,"assunto":"Onboarding"}`, 2))}, nil
		case "/crm/assuntos/42/anotacoes":
			return &olist.Response{Status: http.StatusOK, Body: []byte(page(`{"id":200,"data":"2026-11-22","anotacao":"Customer asked for a discount","usuario":{"id":5,"nome":"Owner"}}`, 1))}, nil
		case "/crm/assuntos/43/anotacoes":
			return &olist.Response{Status: http.StatusOK, Body: []byte(page("", 0))}, nil
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
	}, clock.Now)
	subjectsKind := replicasync.JobKind(replica.SyncedResource("crm_subjects"))
	annotationsKind := replicasync.JobKind(replica.SyncedResource("crm_annotations"))
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: subjectsKind, AccountID: firstReplicaAccount, IdempotencyKey: subjectsKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{subjectsKind: handlers[subjectsKind]}, 2, nil)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: annotationsKind, AccountID: firstReplicaAccount, IdempotencyKey: annotationsKind}); err != nil {
		t.Fatal(err)
	}
	single := map[string]jobs.Handler{annotationsKind: handlers[annotationsKind]}
	// Start, first parent, first collection: the walk is not done.
	driveMap(t, ctx, queue, single, 3, nil)
	if _, done := splitCoverage(t, ctx, pool, firstReplicaAccount, "crm_annotations"); done {
		t.Fatal("first parent collection marked the initial load done")
	}
	// Second parent, second collection, publication: the first list completes.
	driveMap(t, ctx, queue, single, 3, nil)
	if _, done := splitCoverage(t, ctx, pool, firstReplicaAccount, "crm_annotations"); !done {
		t.Fatal("published walk did not mark the initial load done")
	}
}

// A due list job is claimed before any due detail job, whatever their ready
// times, and the detail still drains while lists stay due: each detail lease
// does one unit of work and requeues at once.
// A polling client drains pending details without re-running the list: one
// worker runs a demand and a single lease per round. Each demand routes to
// the detail job while the list keeps its post-completion gap, so the list
// never runs more often than the gap allows.
func TestSplitPollingDemandLeavesRoomForDetail(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var lists, details int
	base := splitOrderFetch(nil, map[string]string{
		"limit=100&offset=0": splitOrderListBody(11, 22, 33),
	})
	handlers := replicasync.HandlersWithClock(pool, func(ctx context.Context, account string, req olist.Request) (*olist.Response, error) {
		if req.Path == "/pedidos" {
			lists++
		} else {
			details++
		}
		return base(ctx, account, req)
	}, clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	detailKind := replicasync.DetailJobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	driveMap(t, ctx, queue, handlers, 2, &kinds)
	if lists != 1 || splitDetailPending(t, ctx, pool, firstReplicaAccount) != 3 {
		t.Fatalf("after list: lists %d, pending %d", lists, splitDetailPending(t, ctx, pool, firstReplicaAccount))
	}
	// One worker: each round polls (demand) and runs a single lease. The
	// demand must not pull the list into its gap, so every lease drains a
	// detail until none is left.
	for range 6 {
		if _, err := replicasync.RequestList(ctx, pool, firstReplicaAccount, replica.Orders, clock.Now); err != nil {
			t.Fatal(err)
		}
		if splitDetailPending(t, ctx, pool, firstReplicaAccount) == 0 {
			break
		}
		driveMap(t, ctx, queue, handlers, 1, &kinds)
	}
	if left := splitDetailPending(t, ctx, pool, firstReplicaAccount); left != 0 {
		t.Fatalf("details did not drain under polling demand: %d left", left)
	}
	for _, kind := range kinds[2:] {
		if kind != detailKind {
			t.Fatalf("polling demand re-ran the list: kinds %v", kinds)
		}
	}
	if lists != 1 || details != 3 {
		t.Fatalf("lists %d details %d, want 1 list and 3 details", lists, details)
	}
	// The list still waits its gap after the last completion.
	if next := splitNextRun(t, ctx, pool, firstReplicaAccount, listKind); !next.After(clock.Now().Add(7 * time.Minute)) {
		t.Fatalf("polling demand pulled the list into its gap: next %v", next)
	}
}

// An incremental run that finds its sweep stale clears the last full time
// with the immediate schedule in one transaction: the next run is a full
// sweep, not another incremental run at once.
func TestSplitInvalidatedSweepRunsFullNext(t *testing.T) {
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
	// The sweep goes stale after the full load completed. Time passes so the
	// demand may pull the stale list again.
	if _, err := pool.Exec(ctx, `UPDATE replica.orders_scan SET ready=false WHERE account_id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	staleDemand(t, ctx, pool, clock, replica.Orders, 16*time.Minute)
	// Start of the incremental run, then its completing page.
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	if saved := splitCheckpoint(t, ctx, pool, firstReplicaAccount, listKind); !saved.LastFull.IsZero() {
		t.Fatalf("stale sweep kept its last full time: %v", saved.LastFull)
	}
	// The next start is a full sweep.
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 1, nil)
	if sweep := splitCheckpoint(t, ctx, pool, firstReplicaAccount, listKind).Sweep; sweep == 0 {
		t.Fatal("run after a stale sweep is not a full sweep")
	}
}

// A list that finds its sweep stale runs one extra full list, then leaves
// the detail jobs room: with no new demand, the detail queue drains to zero
// instead of requeueing another list at once for ever.
func TestSplitListLeavesRoomForDetail(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var details int
	base := splitOrderFetch(nil, map[string]string{
		"limit=100&offset=0": splitOrderListBody(11, 22, 33),
	})
	handlers := replicasync.HandlersWithClock(pool, func(ctx context.Context, account string, req olist.Request) (*olist.Response, error) {
		if req.Path != "/pedidos" {
			details++
		}
		return base(ctx, account, req)
	}, clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	detailKind := replicasync.DetailJobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	if _, err := pool.Exec(ctx, `UPDATE replica.orders_scan SET ready=false WHERE account_id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	// Time passes so the demand may pull the stale list again.
	staleDemand(t, ctx, pool, clock, replica.Orders, 16*time.Minute)
	// Incremental completion, full-list start, full-list completion, three
	// detail loads, one drain: then every later lease would idle.
	var kinds []string
	driveMap(t, ctx, queue, handlers, 8, &kinds)
	if left := splitDetailPending(t, ctx, pool, firstReplicaAccount); left != 0 {
		t.Fatalf("detail did not drain after one extra full list: %d left", left)
	}
	for i, kind := range kinds {
		want := listKind
		if i >= 4 {
			want = detailKind
		}
		if kind != want {
			t.Fatalf("lease %d = %s, want %s (kinds %v)", i, kind, want, kinds)
		}
	}
	if details != 3 {
		t.Fatalf("details loaded %d, want 3", details)
	}
}

// A slow list still leaves the detail jobs room: after a completed run the
// next list starts at least half the interval later, so pending details
// drain between two lists instead of the list staying due for ever.
func TestSplitSlowListLeavesRoomForDetails(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	handlers := replicasync.HandlersWithClock(pool, splitOrderFetch(nil, map[string]string{
		"limit=100&offset=0": splitOrderListBody(11, 22, 33),
	}), clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	detailKind := replicasync.DetailJobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	if splitDetailPending(t, ctx, pool, firstReplicaAccount) != 3 {
		t.Fatal("list did not store pending details")
	}
	// The next list runs slow: its start and its page are 13 minutes apart
	// on a 15 minute interval. Time passes so the demand may pull the stale
	// list again.
	staleDemand(t, ctx, pool, clock, replica.Orders, 16*time.Minute)
	single := map[string]jobs.Handler{listKind: handlers[listKind]}
	driveMap(t, ctx, queue, single, 1, nil)
	clock.Add(13 * time.Minute)
	driveMap(t, ctx, queue, single, 1, nil)
	// The gap is measured in the clock the schedule runs on: a run that
	// took 13 of 15 minutes leaves at least 7.5 minutes, not at once.
	completed := clock.Now()
	next := splitNextRun(t, ctx, pool, firstReplicaAccount, listKind)
	if next.Before(completed.Add(7 * time.Minute)) {
		t.Fatalf("next list too soon after a slow run: %v after %v", next, completed)
	}
	// The clock returns most of the way for the drain phase: rows the demand
	// pulls to at once stay due, like on a real clock. The woken detail
	// drains while the next list waits its gap.
	clock.Add(-13 * time.Minute)
	if err := jobs.NewQueue(pool).RequestRun(ctx, jobs.Request{Kind: detailKind, AccountID: firstReplicaAccount, IdempotencyKey: detailKind}); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	driveMap(t, ctx, queue, handlers, 2, &kinds)
	for _, kind := range kinds {
		if kind != detailKind {
			t.Fatalf("slow list requeued at once: kinds %v", kinds)
		}
	}
	if left := splitDetailPending(t, ctx, pool, firstReplicaAccount); left != 1 {
		t.Fatalf("details did not drain between slow lists: %d left", left)
	}
}

// An upgrade and a detail drain take locks in the same order: while a second
// worker holds the coverage row and the upgrade waits inside its transaction,
// the upgrade already holds the account replica lock, so a concurrent drain
// waits behind the upgrade instead of deadlocking it.
func TestSplitUpgradeDrainShareLockOrder(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var details, markers, items int
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/notas":
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceListBody)}, nil
		case "/notas/7":
			details++
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceDetailBody)}, nil
		case "/notas/7/marcadores":
			markers++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`[{"descricao":"Reviewed"}]`)}, nil
		case "/notas/7/itens/55":
			items++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":55,"valorUnitario":20.85,"tipo":"P","icms":{"valorImposto":0.123}}`)}, nil
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
	}, clock.Now)
	resource := replica.SyncedResource("invoices")
	listKind := replicasync.JobKind(resource)
	detailKind := replicasync.DetailJobKind(resource)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 1, nil)
	if details != 1 {
		t.Fatalf("setup stored no invoice detail: details %d", details)
	}
	// The legacy single-job checkpoint holds the list cursor with its detail
	// progress; the detail job stays drainable with an empty checkpoint.
	var raw json.RawMessage
	if err := pool.QueryRow(ctx, `SELECT checkpoint FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var legacy map[string]any
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy["Stage"] = "detail"
	legacyBody, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=$3
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, listKind, legacyBody); err != nil {
		t.Fatal(err)
	}
	// The new detail job never existed: the upgrade creates it together with
	// the transferred progress, so no worker ever claims it without its state.
	if _, err := pool.Exec(ctx, `DELETE FROM jobs WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind); err != nil {
		t.Fatal(err)
	}
	// Time passes so the demand may pull the stale list again.
	staleDemand(t, ctx, pool, clock, resource, 16*time.Minute)
	// A second worker holds the coverage row while the upgrade runs: every
	// path takes the account lock before the coverage row, so the upgrade
	// and the drain serialize instead of deadlocking.
	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lockConn.Release()
	lockTx, err := lockConn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lockTx.Rollback(ctx)
	if _, err := lockTx.Exec(ctx, `SELECT 1 FROM replica_coverage
 WHERE account_id=$1 AND resource='invoices' FOR UPDATE`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	// The drain worker polls while the upgrade is blocked: the detail job
	// does not exist yet, so it finds nothing to claim and cannot wipe the
	// transfer with a stale snapshot. It follows the upgrade once the row
	// is released.
	claimed := make(chan json.RawMessage, 16)
	bCtx, bStop := context.WithCancel(ctx)
	defer bStop()
	bDone := make(chan error, 1)
	go func() {
		config := jobs.DefaultConfig()
		config.PollInterval = time.Millisecond
		wrapped := map[string]jobs.Handler{detailKind: func(ctx context.Context, work *jobs.Work) error {
			claimed <- append(json.RawMessage(nil), work.Checkpoint...)
			return handlers[detailKind](ctx, work)
		}}
		runner, err := jobs.NewRunner(queue, config, wrapped)
		if err != nil {
			bDone <- err
			return
		}
		bDone <- runner.Run(bCtx)
	}()
	// The upgrade runs while the row is held: it must wait inside its
	// transaction, holding the account lock on the new code.
	aDone := make(chan error, 1)
	go func() {
		runCtx, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		config := jobs.DefaultConfig()
		config.PollInterval = time.Millisecond
		left := 1
		var herr error
		wrapped := map[string]jobs.Handler{listKind: func(ctx context.Context, work *jobs.Work) error {
			err := handlers[listKind](ctx, work)
			herr = err
			if left--; left == 0 {
				stop()
			}
			return err
		}}
		runner, err := jobs.NewRunner(queue, config, wrapped)
		if err != nil {
			aDone <- err
			return
		}
		if err := runner.Run(runCtx); err != nil || left != 0 || herr != nil {
			aDone <- fmt.Errorf("upgrade lease did not complete: %d left: %v handler %v", left, err, herr)
			return
		}
		aDone <- nil
	}()
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		var state string
		if err := pool.QueryRow(deadline, `SELECT state FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, listKind).Scan(&state); err == nil && state == "running" {
			break
		}
		if deadline.Err() != nil {
			t.Fatal("upgrade did not claim its lease")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	// While the upgrade waits on the row it already holds the account lock:
	// every path takes the account lock before writing coverage, so the
	// drain takes locks in the same order. On the old code the upgrade
	// waits holding nothing and the order is inverted.
	var held int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks
 WHERE granted AND locktype='advisory' AND classid=826
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database())`).Scan(&held); err != nil || held != 1 {
		t.Fatalf("upgrade does not hold the account lock while blocked: held %d, err %v", held, err)
	}
	// While blocked the drain claims nothing: there is no detail job yet.
	select {
	case got := <-claimed:
		t.Fatalf("drain claimed before the transfer committed: %s", string(got))
	case <-time.After(300 * time.Millisecond):
	}
	// Release the row: the upgrade commits the transfer with the new job,
	// and the drain follows it. The claimed checkpoint already carries the
	// transferred progress: no worker ever saw the job without its state.
	if err := lockTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-aDone; err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-claimed:
		var seen replicasync.Checkpoint
		if err := json.Unmarshal(got, &seen); err != nil {
			t.Fatal(err)
		}
		if seen.Related == nil {
			t.Fatalf("drain claimed without the transferred progress: %s", string(got))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("drain worker did not follow the committed transfer")
	}
	if saved := splitCheckpoint(t, ctx, pool, firstReplicaAccount, detailKind); saved.Related == nil {
		t.Fatal("legacy related reads did not move to the detail job")
	}
	wait, waitCancel := context.WithTimeout(ctx, 15*time.Second)
	defer waitCancel()
	for {
		var stored bool
		var current replicasync.Checkpoint
		if err := pool.QueryRow(wait, `SELECT (SELECT markers IS NOT NULL FROM replica.invoices
 WHERE account_id=$1 AND olist_id=7), checkpoint::text FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind).Scan(&stored, &raw); err == nil {
			if err := json.Unmarshal(raw, &current); err == nil && stored && current.Related == nil {
				break
			}
		}
		if wait.Err() != nil {
			t.Fatal("detail worker did not run the transferred progress")
		}
		time.Sleep(10 * time.Millisecond)
	}
	bStop()
	if err := <-bDone; err != nil {
		t.Fatal(err)
	}
	if markers != 1 || items != 1 || details != 1 {
		t.Fatalf("related reads did not run once: markers %d items %d details %d", markers, items, details)
	}
}

// initial_load_done is monotonic: once the first complete list drains its
// details, a later list that stores new pending rows cannot unset it.
func TestSplitInitialLoadDoneStaysDone(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var second bool
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path == "/pedidos" {
			params, err := url.ParseQuery(req.RawQuery)
			if err != nil {
				return nil, err
			}
			if params.Get("dataAtualizacao") != "" {
				return &olist.Response{Status: http.StatusOK, Body: []byte(splitEmptyOrderListBody)}, nil
			}
			ids := []int{11, 22, 33}
			if second {
				ids = append(ids, 99)
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitOrderListBody(ids...))}, nil
		}
		id := strings.TrimPrefix(req.Path, "/pedidos/")
		return &olist.Response{Status: http.StatusOK, Body: splitOrderDetailBody(mustAtoi(id))}, nil
	}, clock.Now)
	listKind := replicasync.JobKind(replica.Orders)
	detailKind := replicasync.DetailJobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 4, nil)
	if _, done := splitCoverage(t, ctx, pool, firstReplicaAccount, "orders"); !done {
		t.Fatal("first load did not finish after its details drained")
	}
	// A later full list stores one new pending row. The clock jumps past the
	// interval, so each lease needs its own demand to stay due.
	clock.Add(25 * time.Hour)
	second = true
	demand := func() {
		t.Helper()
		if _, err := replicasync.RequestList(ctx, pool, firstReplicaAccount, replica.Orders, clock.Now); err != nil {
			t.Fatal(err)
		}
	}
	single := map[string]jobs.Handler{listKind: handlers[listKind]}
	demand()
	driveMap(t, ctx, queue, single, 1, nil)
	demand()
	driveMap(t, ctx, queue, single, 1, nil)
	if left := splitDetailPending(t, ctx, pool, firstReplicaAccount); left != 1 {
		t.Fatalf("later list left %d rows pending, want 1", left)
	}
	if _, done := splitCoverage(t, ctx, pool, firstReplicaAccount, "orders"); !done {
		t.Fatal("later pending detail unset the finished initial load")
	}
}

// The upgrade creates the detail job and moves the legacy progress in one
// transaction, before any worker can claim it: while a second worker holds
// the account replica lock and the upgrade waits inside its transaction, the
// detail row is absent, not present without its state. Two workers run
// throughout, so the same test also proves the completion takes no lock a
// detail save takes the other way round.
func TestSplitUpgradeTransfersBeforeClaim(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var details, markers, items int
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/notas":
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceListBody)}, nil
		case "/notas/7":
			details++
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceDetailBody)}, nil
		case "/notas/7/marcadores":
			markers++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`[{"descricao":"Reviewed"}]`)}, nil
		case "/notas/7/itens/55":
			items++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":55,"valorUnitario":20.85,"tipo":"P","icms":{"valorImposto":0.123}}`)}, nil
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
	}, clock.Now)
	resource := replica.SyncedResource("invoices")
	listKind := replicasync.JobKind(resource)
	detailKind := replicasync.DetailJobKind(resource)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 1, nil)
	if details != 1 {
		t.Fatalf("setup stored no invoice detail: details %d", details)
	}
	// The legacy single-job checkpoint held the list cursor with its detail
	// progress; the new detail job never existed.
	var raw json.RawMessage
	if err := pool.QueryRow(ctx, `SELECT checkpoint FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var legacy map[string]any
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy["Stage"] = "detail"
	legacyBody, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=$3
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, listKind, legacyBody); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM jobs WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind); err != nil {
		t.Fatal(err)
	}
	// Time passes so the demand may pull the stale list again.
	staleDemand(t, ctx, pool, clock, resource, 16*time.Minute)
	// A second worker holds the account replica lock while the upgrade runs.
	lockConn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lockConn.Release()
	lockTx, err := lockConn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lockTx.Rollback(ctx)
	if _, err := lockTx.Exec(ctx, `SELECT pg_advisory_xact_lock(826, hashtext($1))`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	// A background runner polls for the detail job with a fast poll, so any
	// claim without transferred state would show in its first snapshot.
	claimed := make(chan json.RawMessage, 16)
	bCtx, bStop := context.WithCancel(ctx)
	defer bStop()
	bDone := make(chan error, 1)
	go func() {
		config := jobs.DefaultConfig()
		config.PollInterval = time.Millisecond
		wrapped := map[string]jobs.Handler{detailKind: func(ctx context.Context, work *jobs.Work) error {
			claimed <- append(json.RawMessage(nil), work.Checkpoint...)
			return handlers[detailKind](ctx, work)
		}}
		runner, err := jobs.NewRunner(queue, config, wrapped)
		if err != nil {
			bDone <- err
			return
		}
		bDone <- runner.Run(bCtx)
	}()
	// The upgrade runs while the lock is held: it must wait inside its
	// transaction without publishing a detail job without its state.
	aDone := make(chan error, 1)
	go func() {
		runCtx, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		config := jobs.DefaultConfig()
		config.PollInterval = time.Millisecond
		left := 1
		var herr error
		wrapped := map[string]jobs.Handler{listKind: func(ctx context.Context, work *jobs.Work) error {
			err := handlers[listKind](ctx, work)
			herr = err
			if left--; left == 0 {
				stop()
			}
			return err
		}}
		runner, err := jobs.NewRunner(queue, config, wrapped)
		if err != nil {
			aDone <- err
			return
		}
		if err := runner.Run(runCtx); err != nil || left != 0 || herr != nil {
			aDone <- fmt.Errorf("upgrade lease did not complete: %d left: %v handler %v", left, err, herr)
			return
		}
		aDone <- nil
	}()
	// Wait until the upgrade claimed its lease, then give it time to reach
	// the held lock: the sampled property is stable on both sides.
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		var state string
		if err := pool.QueryRow(deadline, `SELECT state FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, listKind).Scan(&state); err == nil && state == "running" {
			break
		}
		if deadline.Err() != nil {
			t.Fatal("upgrade did not claim its lease")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	var count int
	var checkpoint *string
	if err := pool.QueryRow(ctx, `SELECT count(*), min(checkpoint::text) FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind).Scan(&count, &checkpoint); err != nil {
		t.Fatal(err)
	}
	select {
	case snapshot := <-claimed:
		t.Fatalf("detail claimed before the upgrade committed: %.80s", snapshot)
	default:
	}
	if count != 0 {
		t.Fatalf("detail job visible before the upgrade committed: %s", *checkpoint)
	}
	// Release the lock: the upgrade commits, the background runner claims
	// the detail job with its transferred state.
	if err := lockTx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-aDone; err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-claimed:
		var seen replicasync.Checkpoint
		if err := json.Unmarshal(got, &seen); err != nil {
			t.Fatal(err)
		}
		if seen.Related == nil {
			t.Fatalf("drain claimed without the transferred progress: %s", string(got))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("drain worker did not follow the committed transfer")
	}
	var snapshot json.RawMessage
	select {
	case snapshot = <-claimed:
	case <-time.After(10 * time.Second):
		t.Fatal("detail worker did not claim after the upgrade")
	}
	var moved replicasync.Checkpoint
	if err := json.Unmarshal(snapshot, &moved); err != nil || moved.Related == nil {
		t.Fatalf("claimed detail has no transferred progress: %.80s", snapshot)
	}
	// The background worker runs the transferred progress itself: wait for
	// the stored markers with no related reads left, reading the database
	// so the counters stay with the worker goroutine until it stops.
	wait, waitCancel := context.WithTimeout(ctx, 15*time.Second)
	defer waitCancel()
	for {
		var stored bool
		var current replicasync.Checkpoint
		if err := pool.QueryRow(wait, `SELECT (SELECT markers IS NOT NULL FROM replica.invoices
 WHERE account_id=$1 AND olist_id=7), checkpoint::text FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind).Scan(&stored, &raw); err == nil {
			if err := json.Unmarshal(raw, &current); err == nil && stored && current.Related == nil {
				break
			}
		}
		if wait.Err() != nil {
			t.Fatal("detail worker did not run the transferred progress")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The detail worker ran after the last restart: the marker read runs
	// once, the stored detail is not fetched again.
	bStop()
	if err := <-bDone; err != nil {
		t.Fatal(err)
	}
	if markers != 1 || items != 1 || details != 1 {
		t.Fatalf("related reads did not run once: markers %d items %d details %d", markers, items, details)
	}
}

// The scheduler never creates a detail job: with a legacy list job in retry
// backoff, a scheduler tick restarts the list row but leaves no detail row
// behind, so no worker can lease a detail job without its transferred state.
// The first claim after the upgrade completion already carries the transfer.
func TestSplitSchedulerNeverCreatesDetailRow(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	clock := &testClock{now: time.Now().UTC().Truncate(time.Microsecond)}
	queue := jobs.NewQueue(pool)
	var details, markers, items int
	handlers := replicasync.HandlersWithClock(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/notas":
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceListBody)}, nil
		case "/notas/7":
			details++
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitInvoiceDetailBody)}, nil
		case "/notas/7/marcadores":
			markers++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`[{"descricao":"Reviewed"}]`)}, nil
		case "/notas/7/itens/55":
			items++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":55,"valorUnitario":20.85,"tipo":"P","icms":{"valorImposto":0.123}}`)}, nil
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
	}, clock.Now)
	resource := replica.SyncedResource("invoices")
	listKind := replicasync.JobKind(resource)
	detailKind := replicasync.DetailJobKind(resource)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: listKind, AccountID: firstReplicaAccount, IdempotencyKey: listKind}); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 2, nil)
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 1, nil)
	if details != 1 {
		t.Fatalf("setup stored no invoice detail: details %d", details)
	}
	// The legacy single-job checkpoint holds the list cursor with its detail
	// progress; the new detail job never existed. The list job exhausted its
	// retries, like a legacy job in retry backoff.
	var raw json.RawMessage
	if err := pool.QueryRow(ctx, `SELECT checkpoint FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var legacy map[string]any
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatal(err)
	}
	legacy["Stage"] = "detail"
	legacyBody, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=$3,state='dead',attempts=5,next_run_at=statement_timestamp()
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, listKind, legacyBody); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM jobs WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind); err != nil {
		t.Fatal(err)
	}
	// A scheduler tick restarts the dead list job and must not create the
	// detail job: it appears only in the list-completion transaction.
	if err := replicasync.TickSchedule(ctx, queue, firstReplicaAccount, []string{listKind, detailKind}, clock.Now()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind).Scan(&count); err != nil || count != 0 {
		t.Fatalf("scheduler tick created a detail job: count %d, err %v", count, err)
	}
	// The restarted list completes the upgrade: the detail job appears with
	// the transferred progress, and the first claim already carries it.
	driveMap(t, ctx, queue, map[string]jobs.Handler{listKind: handlers[listKind]}, 1, nil)
	if saved := splitCheckpoint(t, ctx, pool, firstReplicaAccount, detailKind); saved.Related == nil {
		t.Fatal("legacy related reads did not move to the detail job")
	}
	driveMap(t, ctx, queue, map[string]jobs.Handler{detailKind: handlers[detailKind]}, 3, nil)
	if markers != 1 || items != 1 || details != 1 {
		t.Fatalf("related reads did not run once: markers %d items %d details %d", markers, items, details)
	}
}
