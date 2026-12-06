package ratelimit

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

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
