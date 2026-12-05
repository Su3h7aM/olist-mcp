package proxy

import (
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

func TestFetchForSyncReportsRetriesAndBudgetWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(
			reply{status: http.StatusTooManyRequests, headers: []string{"Retry-After", "0"}},
			reply{status: http.StatusBadRequest, headers: []string{"X-RateLimit-Remaining", "0", "Retry-After", "0"}},
			reply{status: http.StatusOK},
		)
		opts := h.complete(t)
		handler, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		const account = "fictional-account"
		opts.Budgets.For(account).Observe(ratelimit.LaneLive, http.StatusTooManyRequests, http.Header{"Retry-After": {"2"}})
		res, report, err := handler.FetchForSync(t.Context(), account, olist.Request{Path: "/pedidos"})
		if err != nil || res == nil || res.Status != http.StatusOK {
			t.Fatalf("sync response = %v, error = %v", res, err)
		}
		if report.Attempts != 3 || report.RateLimited != 1 || report.BudgetWait != 2*time.Second {
			t.Errorf("sync report = %+v, want 3 calls, one 429 and 2s queued", report)
		}
	})
}

func TestFetchForSyncDefersWhenTheBudgetDoesNotAllowARequest(t *testing.T) {
	limit := func(t *testing.T, budget *ratelimit.Budget) {
		budget.Observe(ratelimit.LaneSync, http.StatusTooManyRequests, http.Header{"Retry-After": {"120"}})
	}
	unavailable := reply{status: http.StatusServiceUnavailable}
	for _, tc := range []struct {
		name    string
		block   func(*testing.T, *ratelimit.Budget)
		replies []reply
		calls   int
		// waits is the time in the budget queue, and retries is the count of
		// retry pauses.
		waits   func(Options, *ratelimit.Budget) time.Duration
		retries int
		// blocked is the Olist limit block that the deferral carries. In these
		// cases it is also its wait.
		blocked time.Duration
		// attempts replaces the count of attempts of the retry policy.
		attempts int
	}{
		{name: "known block", block: limit, replies: []reply{{status: http.StatusOK}}, blocked: 2 * time.Minute},
		{name: "spent quota with a known reset", replies: []reply{{status: http.StatusOK}}, blocked: 2 * time.Minute,
			block: func(t *testing.T, budget *ratelimit.Budget) {
				header := make(http.Header)
				header.Set("X-RateLimit-Remaining", "0")
				header.Set("X-RateLimit-Reset", "120")
				budget.Observe(ratelimit.LaneSync, http.StatusOK, header)
			}},
		{name: "client traffic holds the slots", replies: []reply{{status: http.StatusOK}},
			waits: func(Options, *ratelimit.Budget) time.Duration { return syncWaitLimit },
			block: func(t *testing.T, budget *ratelimit.Budget) {
				for range 3 {
					release, _, err := budget.Acquire(t.Context(), ratelimit.LaneLive)
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(release)
				}
			}},
		{name: "long pause after a limit response", calls: 1, blocked: 2 * time.Minute,
			replies: []reply{{status: http.StatusTooManyRequests, headers: []string{"Retry-After", "120"}}}},
		{name: "long pause after a limit response on the last attempt", calls: 3, retries: 2, blocked: 2 * time.Minute,
			replies: []reply{unavailable, unavailable, {status: http.StatusTooManyRequests, headers: []string{"Retry-After", "120"}}}},
		// The budget caps the block, and so the wait of the deferral.
		{name: "pause above the longest block", calls: 1, blocked: 2 * time.Minute,
			replies: []reply{{status: http.StatusTooManyRequests, headers: []string{"Retry-After", "3600"}}}},
		{name: "pause above the longest duration", calls: 1, blocked: 2 * time.Minute,
			replies: []reply{{status: http.StatusTooManyRequests, headers: []string{"Retry-After", "99999999999999999999"}}}},
		// The budget knows the block of a limit response with no time.
		{name: "limit response without a time", calls: 1, blocked: time.Minute,
			replies: []reply{{status: http.StatusTooManyRequests}}},
		{name: "limit response without a time on the only attempt", calls: 1, blocked: time.Minute, attempts: 1,
			replies: []reply{{status: http.StatusTooManyRequests}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(tc.replies...)
				if tc.attempts > 0 {
					h.options.Retry.Attempts = tc.attempts
				}
				opts := h.complete(t)
				handler, err := New(opts)
				if err != nil {
					t.Fatal(err)
				}
				const account = "fictional-account"
				budget := opts.Budgets.For(account)
				if tc.block != nil {
					tc.block(t, budget)
				}
				var waits, pauses time.Duration
				if tc.waits != nil {
					waits = tc.waits(opts, budget)
				}
				for failures := range tc.retries {
					pauses += opts.Retry.Backoff(failures+1, opts.Jitter)
				}
				start := time.Now()
				res, report, err := handler.FetchForSync(t.Context(), account, olist.Request{Path: "/pedidos"})
				if res != nil || !errors.Is(err, jobs.ErrDeferred) {
					t.Fatalf("sync response = %v, error = %v, want a deferral", res, err)
				}
				if deferral, ok := errors.AsType[*jobs.Deferral](err); !ok || deferral.Block != tc.blocked || deferral.Wait != tc.blocked {
					t.Errorf("deferral = %+v, want a block and a wait of %s", deferral, tc.blocked)
				}
				if elapsed := time.Since(start); elapsed != waits+pauses || report.BudgetWait != waits {
					t.Errorf("elapsed %s, budget wait %s, want %s in the queue and %s in pauses", elapsed, report.BudgetWait, waits, pauses)
				}
				if calls := h.upstream.calls(); calls != tc.calls {
					t.Errorf("upstream calls = %d, want %d", calls, tc.calls)
				}
			})
		})
	}
}

// A long Retry-After on a failure that is not a limit response does not hold
// the sync worker. The failure goes to the backoff of the job or row.
func TestFetchForSyncReturnsAFailureThatAsksForALongPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(reply{status: http.StatusServiceUnavailable, headers: []string{"Retry-After", "3600"}})
		handler, err := New(h.complete(t))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		res, _, err := handler.FetchForSync(t.Context(), "fictional-account", olist.Request{Path: "/pedidos"})
		if res != nil || err == nil || errors.Is(err, jobs.ErrDeferred) {
			t.Fatalf("sync response = %v, error = %v, want a failure", res, err)
		}
		if elapsed, calls := time.Since(start), h.upstream.calls(); elapsed != 0 || calls != 1 {
			t.Errorf("elapsed %s, upstream calls %d, want no pause and one call", elapsed, calls)
		}
	})
}

// A lease of several reads completes at a low share, also with client traffic:
// after its first read, a lease waits for the budget and does not defer. The
// scenarios of the reviews: share 5%, burst 3, 2 slots, 30 requests a minute.
func TestFetchForSyncLeasesOfSeveralReadsCompleteAtALowShare(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reads int
		// client sends 3 reads at this interval when it is not zero.
		client time.Duration
		hours  int
		// want is the lowest count of completed leases. The sync lane gets 1.5
		// reads a minute, less the reads of the client.
		want int
	}{
		// 90 reads in one hour: 30 leases.
		{name: "sync only", reads: 3, hours: 1, want: 28},
		// The client takes 0.6 reads a minute or less: 324 sync reads or more in
		// 6 hours, 32 leases.
		{name: "client bursts", reads: 10, client: 5 * time.Minute, hours: 6, want: 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(reply{status: http.StatusOK})
				h.budget.DefaultPercent, h.budget.Burst, h.budget.MaxConcurrent = 5, 3, 2
				opts := h.complete(t)
				handler, err := New(opts)
				if err != nil {
					t.Fatal(err)
				}
				end := time.Now().Add(time.Duration(tc.hours) * time.Hour)
				if tc.client > 0 {
					go sendClientBursts(t, opts.Budgets.For(syncTestAccount), tc.client, end)
				}
				completed, _ := runSyncLeases(t, handler, tc.reads, end)
				if completed < tc.want {
					t.Errorf("in %d hours: %d leases of %d reads completed, want %d or more", tc.hours, completed, tc.reads, tc.want)
				}
			})
		})
	}
}

// Recurring short limit responses do not stop a lease of several reads: a lease
// waits for a 429 with Retry-After 60 after its first read. Share 50%, burst 3,
// a 429 on each 6th call, one hour. Each lease waits one minute for each 429
// after its first read. want is near 80% of the measured count.
func TestFetchForSyncLeasesCompleteWithRecurringLimitResponses(t *testing.T) {
	for _, tc := range []struct{ reads, want int }{{reads: 6, want: 32}, {reads: 10, want: 19}} {
		t.Run(fmt.Sprintf("%d reads", tc.reads), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				replies := make([]reply, 3000)
				for i := range replies {
					replies[i] = reply{status: http.StatusOK}
					if i%6 == 5 {
						replies[i] = reply{status: http.StatusTooManyRequests, headers: []string{"Retry-After", "60"}}
					}
				}
				h := newHarness(replies...)
				h.budget.DefaultPercent, h.budget.Burst, h.budget.MaxConcurrent = 50, 3, 2
				handler, err := New(h.complete(t))
				if err != nil {
					t.Fatal(err)
				}
				completed, _ := runSyncLeases(t, handler, tc.reads, time.Now().Add(time.Hour))
				if completed < tc.want {
					t.Errorf("in one hour: %d leases of %d reads completed, want %d or more", completed, tc.reads, tc.want)
				}
			})
		})
	}
}

// The first read of a lease defers at once when its wait is longer than
// syncWaitLimit, so that an account at a low share does not hold a worker while
// it waits. A block that starts during the wait of a first read also defers it
// at once. Share 5% gives one token each 40 seconds; a sync read needs two.
func TestFetchForSyncDefersTheFirstReadOfALeaseAtOnce(t *testing.T) {
	setup := func(t *testing.T) (*Handler, *ratelimit.Budget, *harness) {
		h := newHarness(reply{status: http.StatusOK})
		h.budget.DefaultPercent, h.budget.Burst = 5, 3
		opts := h.complete(t)
		handler, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		// A lease of three reads: the third waits 40 seconds for its tokens and
		// leaves one token.
		if completed, deferred := runSyncLeases(t, handler, 3, time.Now().Add(time.Second)); completed != 1 || deferred != 0 {
			t.Fatalf("first lease: %d completed, %d deferred", completed, deferred)
		}
		return handler, opts.Budgets.For(syncTestAccount), h
	}
	read := func(t *testing.T, handler *Handler) (time.Duration, error) {
		start := time.Now()
		_, _, err := handler.FetchForSync(WithSyncLease(t.Context()), syncTestAccount, olist.Request{Path: "/pedidos"})
		return time.Since(start), err
	}
	t.Run("pacing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			handler, _, h := setup(t)
			calls := h.upstream.calls()
			elapsed, err := read(t, handler)
			deferral, ok := errors.AsType[*jobs.Deferral](err)
			if !ok || deferral.Wait != 40*time.Second || deferral.Block != 0 || elapsed != 0 {
				t.Fatalf("deferral %+v after %s, error %v; want a wait of 40s at once", deferral, elapsed, err)
			}
			if h.upstream.calls() != calls {
				t.Error("a deferred first read called Olist")
			}
		})
	})
	// The tokens of the read need longer than the block: the job waits for both.
	t.Run("block shorter than the pacing", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			handler, budget, _ := setup(t)
			budget.Observe(ratelimit.LaneLive, http.StatusTooManyRequests, http.Header{"Retry-After": {"35"}})
			elapsed, err := read(t, handler)
			deferral, ok := errors.AsType[*jobs.Deferral](err)
			if !ok || deferral.Block != 35*time.Second || deferral.Wait != 40*time.Second || elapsed != 0 {
				t.Fatalf("deferral %+v after %s, error %v; want a block of 35s and a wait of 40s", deferral, elapsed, err)
			}
		})
	})
	t.Run("block during the wait", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			handler, budget, _ := setup(t)
			time.Sleep(20 * time.Second)
			go func() {
				time.Sleep(time.Second)
				budget.Observe(ratelimit.LaneLive, http.StatusTooManyRequests, http.Header{"Retry-After": {"60"}})
			}()
			elapsed, err := read(t, handler)
			deferral, ok := errors.AsType[*jobs.Deferral](err)
			if !ok || deferral.Block != time.Minute || elapsed != time.Second {
				t.Fatalf("deferral %+v after %s, error %v; want the block at once", deferral, elapsed, err)
			}
		})
	})
}

const syncTestAccount = "fictional-account"

// runSyncLeases runs leases of reads until end. A deferred lease starts again
// after the delay of the job runner (without its jitter).
func runSyncLeases(t *testing.T, handler *Handler, reads int, end time.Time) (completed, deferred int) {
	t.Helper()
	for time.Now().Before(end) {
		lease := func() error {
			ctx := WithSyncLease(t.Context())
			for range reads {
				if _, _, err := handler.FetchForSync(ctx, syncTestAccount, olist.Request{Path: "/pedidos"}); err != nil {
					return err
				}
			}
			return nil
		}
		err := lease()
		if err == nil {
			completed++
			continue
		}
		deferral, ok := errors.AsType[*jobs.Deferral](err)
		if !ok {
			t.Fatal(err)
		}
		deferred++
		delay := max(deferral.Block, deferral.Wait)
		if delay == 0 {
			delay = 15 * time.Second
		}
		time.Sleep(delay)
	}
	return completed, deferred
}

// sendClientBursts sends 3 client reads at each interval until end.
func sendClientBursts(t *testing.T, budget *ratelimit.Budget, interval time.Duration, end time.Time) {
	for time.Now().Before(end) {
		var wg sync.WaitGroup
		for range 3 {
			wg.Go(func() {
				release, _, err := budget.Acquire(t.Context(), ratelimit.LaneLive)
				if err != nil {
					t.Error(err)
					return
				}
				time.Sleep(100 * time.Millisecond)
				release()
			})
		}
		wg.Wait()
		time.Sleep(interval)
	}
}
