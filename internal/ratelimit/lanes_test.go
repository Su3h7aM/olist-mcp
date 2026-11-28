package ratelimit

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

func TestPriorityOverSlotsAndTokens(t *testing.T) {
	for name, burst := range map[string]int{"free slot": 4, "next token": 1} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := testConfig()
				cfg.Burst, cfg.MaxConcurrent = burst, 1
				budget, clock := newBudget(t, cfg)
				release := mustGrant(t, start(t.Context(), budget))
				if burst == 1 {
					release()
				}
				syncRead := startInLane(t.Context(), budget, LaneSync)
				through := startInLane(t.Context(), budget, LaneReadThrough)
				live := start(t.Context(), budget)
				for _, pending := range []<-chan result{syncRead, through, live} {
					mustPending(t, pending)
				}

				for _, pending := range []<-chan result{live, through, syncRead} {
					release()
					if burst == 1 {
						clock.advance(time.Second)
					} else {
						synctest.Wait()
					}
					release = mustGrant(t, pending)
				}
				release()
			})
		})
	}
}

func TestLiveAndWriteSharePriority(t *testing.T) {
	for _, firstLane := range []Lane{LaneLive, LaneWrite} {
		synctest.Test(t, func(t *testing.T) {
			cfg := testConfig()
			cfg.MaxConcurrent = 1
			budget, _ := newBudget(t, cfg)
			release := mustGrant(t, startInLane(t.Context(), budget, LaneWrite))
			through := startInLane(t.Context(), budget, LaneReadThrough)
			first := startInLane(t.Context(), budget, firstLane)
			second := startInLane(t.Context(), budget, LaneLive+LaneWrite-firstLane)
			for _, pending := range []<-chan result{first, second, through} {
				release()
				synctest.Wait()
				release = mustGrant(t, pending)
			}
			release()
		})
	}
}

func TestReadAndWriteRefillSeparately(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Burst = 1
		budget, clock := newBudget(t, cfg)
		mustGrant(t, start(t.Context(), budget))()
		mustGrant(t, startInLane(t.Context(), budget, LaneWrite))()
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
		cfg.PerMinute, cfg.WritePerMinute = 600, 600
		budget, clock := newBudget(t, cfg)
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

func TestSyncShareUsesLearnedReadRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget, clock := newBudget(t, testConfig())
		mustGrant(t, startInLane(t.Context(), budget, LaneSync))()
		waiting := startInLane(t.Context(), budget, LaneSync)
		budget.Observe(LaneReadThrough, http.StatusOK, headers(headerLimit, "40"))
		budget.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "25"))
		mustGrant(t, start(t.Context(), budget))()
		clock.advance(8*time.Second - time.Millisecond)
		mustPending(t, waiting)
		clock.advance(time.Millisecond)
		mustGrant(t, waiting)()
	})
}

func TestLiveKeepsProgressWithSyncWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Burst, cfg.MaxConcurrent, cfg.SyncPercent = 1, 1, 100
		budget, clock := newBudget(t, cfg)
		release := mustGrant(t, startInLane(t.Context(), budget, LaneSync))
		backlog := startInLane(t.Context(), budget, LaneSync)
		for range 10 {
			live := start(t.Context(), budget)
			release()
			clock.advance(time.Second)
			mustPending(t, backlog)
			release = mustGrant(t, live)
		}
		release()
		clock.advance(time.Second)
		mustGrant(t, backlog)()
	})
}

func TestCanceledWriteUnblocksLowerPriority(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Burst = 1
		budget, _ := newBudget(t, cfg)
		mustGrant(t, startInLane(t.Context(), budget, LaneWrite))()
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

func TestRetryAfterFromSyncBlocksEveryLane(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Burst = 3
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
		}
	})
}

func TestWriteHeadersChangeOnlyWriteQuota(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		budget, clock := newBudget(t, testConfig())
		budget.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "25", headerRemaining, "10", headerReset, "3"))
		if got := budget.quotas[writeQuota].limiter.Limit(); got != perMinute(15) {
			t.Errorf("write rate = %v, want %v", got, perMinute(15))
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
