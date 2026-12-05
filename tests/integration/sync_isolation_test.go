//go:build integration

package integration

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

const isolationTokenPrefix = "fictional-token-"

// isolationOlist is the token source and the fake Olist transport of the sync
// proxy. A token names its account, so the transport counts calls per account.
type isolationOlist struct {
	mu    sync.Mutex
	calls map[string]int
	// respond, when set, gives the status and headers of each answer in place
	// of the lists.
	respond func(path string) (int, http.Header)
}

func (o *isolationOlist) BySlug(context.Context, string) (accounts.Account, error) {
	return accounts.Account{}, proxy.ErrAccountNotFound
}

func (o *isolationOlist) Token(_ context.Context, accountID string) (string, error) {
	return isolationTokenPrefix + accountID, nil
}

func (o *isolationOlist) Rejected(context.Context, string, string) error { return nil }

func (o *isolationOlist) RoundTrip(r *http.Request) (*http.Response, error) {
	_, account, _ := strings.Cut(r.Header.Get("Authorization"), isolationTokenPrefix)
	o.mu.Lock()
	o.calls[account]++
	o.mu.Unlock()
	if o.respond != nil {
		status, header := o.respond(r.URL.Path)
		return &http.Response{StatusCode: status, Header: header, Body: http.NoBody, Request: r}, nil
	}
	body := splitEmptyOrderListBody
	if r.URL.Query().Get("dataAtualizacao") == "" && account == firstReplicaAccount && strings.HasSuffix(r.URL.Path, "/pedidos") {
		body = splitOrderListBody(5)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func (o *isolationOlist) count(account string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls[account]
}

// newIsolationSync returns the production sync handlers on the real proxy and
// account budgets, with a fake Olist behind them.
func newIsolationSync(t *testing.T, pool *pgxpool.Pool) (map[string]jobs.Handler, *ratelimit.Registry, *isolationOlist) {
	t.Helper()
	fake := &isolationOlist{calls: make(map[string]int)}
	client, err := olist.New(olist.Config{BaseURL: "https://olist.test/public-api/v3", Timeout: 5 * time.Second, MaxResponseBytes: 1 << 16, Transport: fake})
	if err != nil {
		t.Fatal(err)
	}
	budgets, err := ratelimit.NewRegistry(ratelimit.Config{DefaultPercent: 100, Burst: 4, MaxConcurrent: 2, MaxBlock: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	reads, err := proxy.New(proxy.Options{Accounts: fake, Tokens: fake, Client: client, Budgets: budgets,
		Retry: proxy.RetryPolicy{Attempts: 1, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond}, Timeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return replicasync.HandlersWithLogger(pool, reads.FetchForSync, nil), budgets, fake
}

func only(handlers map[string]jobs.Handler, kinds ...string) map[string]jobs.Handler {
	selected := make(map[string]jobs.Handler, len(kinds))
	for _, kind := range kinds {
		selected[kind] = handlers[kind]
	}
	return selected
}

// startWorkers runs the workers of one runner until the returned stop or the end
// of the test.
func startWorkers(t *testing.T, queue *jobs.Queue, config jobs.Config, handlers map[string]jobs.Handler, count int) (stop func()) {
	t.Helper()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	var workers sync.WaitGroup
	for range count {
		workers.Go(func() {
			if err := runner.Run(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	stop = sync.OnceFunc(func() {
		cancel()
		workers.Wait()
	})
	t.Cleanup(stop)
	return stop
}

// eventuallyTrue waits until a query that answers one boolean answers true.
func eventuallyTrue(t *testing.T, pool *pgxpool.Pool, what, query string, args ...any) {
	t.Helper()
	eventually(t, what, func() bool {
		t.Helper()
		var ok bool
		if err := pool.QueryRow(t.Context(), query, args...).Scan(&ok); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		return ok
	})
}

const (
	listObserved = `SELECT EXISTS (SELECT FROM replica_coverage WHERE account_id=$1 AND resource='orders' AND list_observed_at IS NOT NULL)`
	// jobDeferred matches a job that waits for the end of a limit block of two
	// minutes after a deferral.
	jobDeferred = `SELECT EXISTS (SELECT FROM jobs WHERE account_id=$1 AND kind=$2 AND state='pending' AND attempts=0
 AND last_error='' AND lease_owner IS NULL AND next_run_at BETWEEN clock_timestamp()+interval '100 seconds' AND clock_timestamp()+interval '130 seconds')`
)

func enqueueKind(t *testing.T, queue *jobs.Queue, account, kind string) {
	t.Helper()
	if _, err := queue.Enqueue(t.Context(), jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
}

func TestSyncAccountThatWaitsForItsBudgetDoesNotStopOtherAccounts(t *testing.T) {
	pool := newOrderReplicaPool(t)
	handlers, budgets, fake := newIsolationSync(t, pool)
	queue := jobs.NewQueue(pool)
	// Client traffic holds each request slot of the first account.
	var held []func()
	for range 2 {
		release, _, err := budgets.For(firstReplicaAccount).Acquire(t.Context(), ratelimit.LaneLive)
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, release)
	}
	orders := replicasync.JobKind(replica.SyncedResource("orders"))
	contacts := replicasync.JobKind(replica.SyncedResource("contacts"))
	// Both jobs of the first account are older than the job of the second one.
	enqueueKind(t, queue, firstReplicaAccount, orders)
	enqueueKind(t, queue, firstReplicaAccount, contacts)
	enqueueKind(t, queue, secondReplicaAccount, orders)
	startWorkers(t, queue, jobs.DefaultConfig(), only(handlers, orders, contacts), 2)
	eventuallyTrue(t, pool, "second account syncs while the first one waits", listObserved, secondReplicaAccount)
	// Between two leases of the first account both of its jobs can be pending
	// for a short time, so wait for the state.
	eventuallyTrue(t, pool, "first account has one lease that waits", `SELECT count(*) FILTER (WHERE state='running')=1
 AND count(*) FILTER (WHERE state='pending')=1 FROM jobs WHERE account_id=$1 AND kind=ANY($2)`, firstReplicaAccount, []string{orders, contacts})
	if calls := fake.count(firstReplicaAccount); calls != 0 {
		t.Fatalf("first account: %d calls while its slots are held", calls)
	}
	for _, release := range held {
		release()
	}
	eventuallyTrue(t, pool, "first account syncs after its slots are free", listObserved, firstReplicaAccount)
}

func TestSyncBlockedBudgetDefersListAndDetailJobs(t *testing.T) {
	pool := newOrderReplicaPool(t)
	handlers, budgets, fake := newIsolationSync(t, pool)
	queue := jobs.NewQueue(pool)
	resource := replica.SyncedResource("orders")
	list, detail := replicasync.JobKind(resource), replicasync.DetailJobKind(resource)
	// The first account stores one order with a pending detail.
	enqueueKind(t, queue, firstReplicaAccount, list)
	stop := startWorkers(t, queue, jobs.DefaultConfig(), only(handlers, list), 1)
	eventuallyTrue(t, pool, "first list", listObserved, firstReplicaAccount)
	stop()
	budgets.For(firstReplicaAccount).Observe(ratelimit.LaneSync, http.StatusTooManyRequests, http.Header{"Retry-After": {"120"}})
	calls := fake.count(firstReplicaAccount)
	wakeTestJob(t, t.Context(), pool, list)
	enqueueKind(t, queue, secondReplicaAccount, list)
	var mu sync.Mutex
	var failed []string
	config := jobs.DefaultConfig()
	config.OnFailure = func(job jobs.Job, _ error) {
		mu.Lock()
		defer mu.Unlock()
		failed = append(failed, job.Kind)
	}
	// One worker is enough: a known long block does not hold it.
	stop = startWorkers(t, queue, config, only(handlers, list, detail), 1)
	eventuallyTrue(t, pool, "second account syncs", listObserved, secondReplicaAccount)
	for _, kind := range []string{list, detail} {
		eventuallyTrue(t, pool, kind+" is deferred", jobDeferred, firstReplicaAccount, kind)
	}
	stop()
	var rowFailures, coverageErrors int
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM replica_row_failures WHERE account_id=$1),
 (SELECT count(*) FROM replica_coverage WHERE account_id=$1 AND last_error<>'')`, firstReplicaAccount).Scan(&rowFailures, &coverageErrors); err != nil {
		t.Fatal(err)
	}
	if rowFailures != 0 || coverageErrors != 0 || len(failed) != 0 || fake.count(firstReplicaAccount) != calls || splitDetailPending(t, t.Context(), pool, firstReplicaAccount) != 1 {
		t.Fatalf("deferral counted as a failure: %d row failures, %d coverage errors, reports %v, %d new calls",
			rowFailures, coverageErrors, failed, fake.count(firstReplicaAccount)-calls)
	}
}

// The registered handlers give each lease its own read state in the real proxy.
// A limit response that asks for one minute defers the first read of a lease.
// After the first response it does not: here it fails the only attempt.
func TestSyncHandlersGiveEachLeaseItsReadState(t *testing.T) {
	sweep := newConfirmationSweep(t, 2, func(int) (*olist.Response, error) {
		return nil, errors.New("fictional read outside the real proxy")
	})
	handlers, _, fake := newIsolationSync(t, sweep.pool)
	var paths []string
	fake.respond = func(path string) (int, http.Header) {
		paths = append(paths, path)
		if strings.HasSuffix(path, "/pedidos/1") {
			return http.StatusNotFound, make(http.Header)
		}
		return http.StatusTooManyRequests, http.Header{"Retry-After": {"60"}}
	}
	list := replicasync.JobKind(replica.Orders)
	sweep.handler = handlers[list]
	sweep.retryLease()
	if len(paths) != 2 {
		t.Fatalf("reads of the lease = %v, want the checks of orders 1 and 2", paths)
	}
	if job := readOutageJob(t, sweep.pool, list); job.state != "pending" || job.attempts != 1 {
		t.Fatalf("job = %+v, want one failed attempt and no deferral", job)
	}
}

func TestSyncScheduleContinuesAfterOneAccountFails(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `CREATE FUNCTION reject_first_account_jobs() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
  IF NEW.account_id = '`+firstReplicaAccount+`' THEN RAISE EXCEPTION 'fictional schedule failure'; END IF;
  RETURN NEW;
 END $$;
 CREATE TRIGGER reject_first_account_jobs BEFORE INSERT ON jobs FOR EACH ROW EXECUTE FUNCTION reject_first_account_jobs()`); err != nil {
		t.Fatal(err)
	}
	kind := replicasync.JobKind(replica.SyncedResource("orders"))
	var failed []string
	replicasync.ScheduleAccounts(ctx, jobs.NewQueue(pool), []string{firstReplicaAccount, secondReplicaAccount}, []string{kind},
		time.Now(), func(account string, _ error) { failed = append(failed, account) })
	var scheduled []string
	if err := pool.QueryRow(ctx, `SELECT array_agg(account_id::text) FROM jobs`).Scan(&scheduled); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(failed, []string{firstReplicaAccount}) || !slices.Equal(scheduled, []string{secondReplicaAccount}) {
		t.Fatalf("failed accounts %v, scheduled accounts %v", failed, scheduled)
	}
}
