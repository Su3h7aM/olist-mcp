package ratelimit

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

func TestPriorityOverSlotsAndTokens(t *testing.T) {
	for _, name := range []string{"free slot", "next token"} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := testConfig()
				cfg.Burst, cfg.MaxConcurrent = 4, 2
				if name == "next token" {
					cfg.Burst = 2
				}
				budget, clock := newBudget(t, cfg)
				var first, second func()
				if name == "free slot" {
					first = mustGrant(t, startInLane(t.Context(), budget, LaneWrite))
					second = mustGrant(t, startInLane(t.Context(), budget, LaneWrite))
				} else {
					for range cfg.Burst {
						mustGrant(t, start(t.Context(), budget))()
					}
				}
				syncRead := startInLane(t.Context(), budget, LaneSync)
				through := startInLane(t.Context(), budget, LaneReadThrough)
				live := start(t.Context(), budget)
				for _, pending := range []<-chan result{syncRead, through, live} {
					mustPending(t, pending)
				}

				if name == "free slot" {
					first()
					synctest.Wait()
				} else {
					clock.advance(time.Second)
				}
				mustGrant(t, live)()
				if name == "next token" {
					clock.advance(time.Second)
				} else {
					synctest.Wait()
				}
				mustGrant(t, through)()
				mustPending(t, syncRead)
				if name == "free slot" {
					second()
					clock.advance(time.Second)
				} else {
					clock.advance(2 * time.Second)
				}
				mustGrant(t, syncRead)()
			})
		})
	}
}

func TestLiveAndWriteSharePriority(t *testing.T) {
	for _, firstLane := range []Lane{LaneLive, LaneWrite} {
		synctest.Test(t, func(t *testing.T) {
			cfg := testConfig()
			cfg.MaxConcurrent, cfg.Burst = 2, 4
			budget, clock := newBudget(t, cfg)
			release := mustGrant(t, startInLane(t.Context(), budget, LaneWrite))
			held := mustGrant(t, startInLane(t.Context(), budget, LaneWrite))
			through := startInLane(t.Context(), budget, LaneReadThrough)
			first := startInLane(t.Context(), budget, firstLane)
			second := startInLane(t.Context(), budget, LaneLive+LaneWrite-firstLane)
			for _, pending := range []<-chan result{first, second, through} {
				mustPending(t, pending)
			}
			for _, pending := range []<-chan result{first, second} {
				release()
				synctest.Wait()
				release = mustGrant(t, pending)
			}
			release()
			clock.advance(time.Second)
			mustGrant(t, through)()
			held()
		})
	}
}

func TestReadAndWriteRefillSeparately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		budget, clock := newBudget(t, cfg)
		for range cfg.Burst {
			mustGrant(t, start(t.Context(), budget))()
			mustGrant(t, startInLane(t.Context(), budget, LaneWrite))()
		}
		write := startInLane(t.Context(), budget, LaneWrite)
		read := start(t.Context(), budget)
		clock.advance(time.Second)
		mustGrant(t, read)()
		mustPending(t, write)
		clock.advance(time.Second)
		mustGrant(t, write)()
	})
}

func TestReadAndWriteShareShortLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		budget, clock := newBudget(t, cfg)
		budget.Observe(LaneLive, http.StatusOK, headers(headerLimit, "600"))
		budget.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "600"))
		for _, lane := range []Lane{LaneLive, LaneWrite, LaneLive, LaneWrite} {
			mustGrant(t, startInLane(t.Context(), budget, lane))()
		}
		read := start(t.Context(), budget)
		write := startInLane(t.Context(), budget, LaneWrite)
		clock.advance(time.Second - time.Millisecond)
		mustPending(t, read)
		mustPending(t, write)
		clock.advance(time.Millisecond)
		mustGrant(t, read)()
		mustGrant(t, write)()
	})
}

func TestIdleSyncUsesFullShareWithOneTokenKeptForClients(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		clock := newFakeClock()
		cfg.Clock = clock
		budget := newRegistry(t, cfg).For("idle")
		budget.Observe(LaneSync, http.StatusOK, headers(headerLimit, "80"))
		budget.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "25"))
		mustGrant(t, startInLane(t.Context(), budget, LaneSync))()
		for range 39 {
			waiting := startInLane(t.Context(), budget, LaneSync)
			clock.advance(1500*time.Millisecond - time.Nanosecond)
			mustPending(t, waiting)
			clock.advance(time.Nanosecond)
			mustGrant(t, waiting)()
		}
		if got := budget.usage().Starts[LaneSync]; got != 40 {
			t.Fatalf("idle account started %d sync requests in one minute, want 40", got)
		}
		mustGrant(t, start(t.Context(), budget))()
	})
}

func TestLiveBurstGetsReserveAndNextTokensBeforeSync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.MaxConcurrent = 2
		budget, clock := newBudget(t, cfg)
		release := mustGrant(t, startInLane(t.Context(), budget, LaneSync))
		backlog := startInLane(t.Context(), budget, LaneSync)
		first := mustGrant(t, start(t.Context(), budget))
		first()
		const waitingClients = 5
		var burst [waitingClients]<-chan result
		for index := range burst {
			burst[index] = start(t.Context(), budget)
		}
		for _, live := range burst {
			mustPending(t, live)
			clock.advance(time.Second)
			mustPending(t, backlog)
			mustGrant(t, live)()
		}
		release()
		clock.advance(time.Second)
		mustPending(t, backlog)
		clock.advance(time.Second)
		mustGrant(t, backlog)()
		if got := budget.usage().Starts; got != [laneCount]int{LaneLive: 6, LaneSync: 2} {
			t.Fatalf("recent lane counts = %v", got)
		}
		clock.advance(time.Minute)
		if got := budget.usage().Starts; got != [laneCount]int{} {
			t.Fatalf("expired lane counts = %v", got)
		}
	})
}

func TestSyncCanOnlyDelayAReservedLiveRequestUntilShortLimitRefill(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Burst = OlistShortLimit
		budget, clock := newBudget(t, cfg)
		budget.Observe(LaneLive, http.StatusOK, headers(headerLimit, "60000"))
		for range OlistShortLimit - 1 {
			mustGrant(t, startInLane(t.Context(), budget, LaneSync))()
		}
		clock.advance(time.Millisecond)
		held := mustGrant(t, startInLane(t.Context(), budget, LaneSync))
		live := start(t.Context(), budget)
		clock.advance(time.Second - time.Millisecond - time.Nanosecond)
		mustPending(t, live)
		clock.advance(time.Nanosecond)
		mustGrant(t, live)()
		held()
	})
}

func TestCanceledWriteUnblocksLowerPriority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		budget, _ := newBudget(t, cfg)
		for range cfg.Burst {
			mustGrant(t, startInLane(t.Context(), budget, LaneWrite))()
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		write := startInLane(ctx, budget, LaneWrite)
		through := startInLane(t.Context(), budget, LaneReadThrough)
		mustPending(t, write)
		mustPending(t, through)
		cancel()
		synctest.Wait()
		assertWaitError(t, mustReturn(t, write), context.Canceled, 0)
		mustGrant(t, through)()
	})
}

func TestShareChangeReschedulesQueuedWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget, clock := newBudget(t, testConfig())
		budget.Observe(LaneLive, http.StatusOK, headers(headerLimit, "50"))
		budget.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "30"))
		if err := budget.SetShare(accounts.BudgetShare{ReadPercent: 20, WritePercent: 100}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			mustGrant(t, start(t.Context(), budget))()
		}
		waiting := start(t.Context(), budget)
		clock.advance(600 * time.Millisecond)
		mustPending(t, waiting)
		if err := budget.SetShare(accounts.BudgetShare{ReadPercent: 100, WritePercent: 10}); err != nil {
			t.Fatal(err)
		}
		clock.advance(1080*time.Millisecond - time.Nanosecond)
		mustPending(t, waiting)
		clock.advance(time.Nanosecond)
		mustGrant(t, waiting)()
		if got := budget.quotas[writeQuota].limiter.Limit(); got != perMinute(3) {
			t.Fatalf("updated write rate = %v, want %v", got, perMinute(3))
		}
	})
}

func TestRetryAfterFromSyncBlocksEveryLane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Burst = 4
		budget, clock := newBudget(t, cfg)
		budget.Observe(LaneSync, http.StatusTooManyRequests, headers(headerRetryAfter, "2", headerReset, "30"))
		var waits [laneCount]<-chan result
		for lane := range laneCount {
			waits[lane] = startInLane(t.Context(), budget, lane)
		}
		clock.advance(2*time.Second - time.Millisecond)
		for _, pending := range waits {
			mustPending(t, pending)
		}
		clock.advance(time.Millisecond)
		for _, pending := range waits {
			mustGrant(t, pending)()
			synctest.Wait()
		}
	})
}

func TestWriteHeadersChangeOnlyWriteQuota(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget, clock := newBudget(t, testConfig())
		budget.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "25", headerRemaining, "0", headerReset, "3"))
		if got := budget.quotas[writeQuota].limiter.Limit(); got != perMinute(25) {
			t.Errorf("write rate = %v, want %v", got, perMinute(25))
		}
		if got := budget.quotas[readQuota].limiter.Limit(); got != perMinute(60) {
			t.Errorf("read rate = %v, want %v", got, perMinute(60))
		}
		write := startInLane(t.Context(), budget, LaneWrite)
		mustGrant(t, start(t.Context(), budget))()
		mustPending(t, write)
		clock.advance(3 * time.Second)
		mustGrant(t, write)()
	})
}
