package ratelimit

import (
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Many goroutines use several accounts at the same time. The test uses the
// system clock, which is virtual in a synctest bubble. Each request is long
// enough for the concurrency cap to limit the callers, not only the rate.
func TestConcurrentUse(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const accounts, callers, requests = 4, 25, 20
		cfg := Config{PerMinute: 6000, WritePerMinute: 60, SyncPercent: 25, Burst: 3, MaxConcurrent: 3, Reserve: 10, MaxBlock: time.Minute}
		r := newRegistry(t, cfg)
		begin := time.Now()

		var wg sync.WaitGroup
		var reachedCap [accounts]atomic.Bool
		for account := range accounts {
			var inFlight, granted atomic.Int64
			id := "empresa_" + strconv.Itoa(account)
			for caller := range callers {
				wg.Go(func() {
					b := r.For(id)
					for request := range requests {
						release, err := b.Acquire(t.Context(), LaneLive)
						if err != nil {
							t.Errorf("%s: %v", id, err)
							return
						}
						switch n := inFlight.Add(1); {
						case n > int64(cfg.MaxConcurrent):
							t.Errorf("%s: %d requests in flight", id, n)
						case n == int64(cfg.MaxConcurrent):
							reachedCap[account].Store(true)
						}
						n := granted.Add(1)
						// 6000 per minute is one each 10 ms, after the burst.
						if most := int64(cfg.Burst) + int64(time.Since(begin)/(10*time.Millisecond)); n > most {
							t.Errorf("%s: %d grants after %s", id, n, time.Since(begin))
						}
						time.Sleep(200 * time.Millisecond) // virtual time
						if (caller+request)%97 == 0 {
							b.Observe(LaneLive, 429, headers(headerRetryAfter, "1"))
						} else {
							b.Observe(LaneLive, 200, headers(headerLimit, "1000", headerRemaining, "500", headerReset, "30"))
						}
						_ = b.Stats()
						inFlight.Add(-1)
						release()
					}
				})
			}
		}
		wg.Wait()
		// Without this, the check of the cap above could pass with no effect.
		for account := range reachedCap {
			if !reachedCap[account].Load() {
				t.Errorf("account %d: the requests in flight never reached the cap", account)
			}
		}
	})
}
