package ratelimit

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestNewRegistryRejectsBadConfig(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"no rate":           func(c *Config) { c.PerMinute = 0 },
		"no write rate":     func(c *Config) { c.WritePerMinute = 0 },
		"no sync share":     func(c *Config) { c.SyncPercent = 0 },
		"excess sync share": func(c *Config) { c.SyncPercent = 101 },
		"no burst":          func(c *Config) { c.Burst = 0 },
		"no concurrency":    func(c *Config) { c.MaxConcurrent = 0 },
		"negative reserve":  func(c *Config) { c.Reserve = -1 },
		"no maximum block":  func(c *Config) { c.MaxBlock = 0 },
	} {
		cfg := testConfig()
		change(&cfg)
		if _, err := NewRegistry(cfg); err == nil {
			t.Errorf("%s: NewRegistry accepted %+v", name, cfg)
		}
	}
}

func TestRegistryKeepsOneBudgetPerAccount(t *testing.T) {
	r := newRegistry(t, testConfig())
	if r.For("a") != r.For("a") {
		t.Error("same account got two budgets")
	}
	if r.For("a") == r.For("b") {
		t.Error("two accounts share a budget")
	}
}

func TestBurstThenSteadyRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, clock := newBudget(t, testConfig())
		mustGrant(t, start(t.Context(), b))
		mustGrant(t, start(t.Context(), b))

		for range 2 {
			next := start(t.Context(), b)
			clock.advance(time.Second - time.Millisecond)
			mustPending(t, next)
			clock.advance(time.Millisecond)
			mustGrant(t, next)
		}
	})
}

func TestConcurrencyCap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.MaxConcurrent, cfg.Burst = 1, 10
		b, _ := newBudget(t, cfg)

		first := mustGrant(t, start(t.Context(), b))
		second := start(t.Context(), b)
		mustPending(t, second)

		first()
		synctest.Wait()
		release := mustGrant(t, second)

		// A second call to an old release must not free the slot of another call.
		first()
		third := start(t.Context(), b)
		mustPending(t, third)
		release()
		synctest.Wait()
		mustGrant(t, third)
	})
}

func TestAccountsAreIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.MaxConcurrent, cfg.Burst, cfg.Clock = 1, 1, newFakeClock()
		r := newRegistry(t, cfg)
		a, b := r.For("a"), r.For("b")

		// Account a uses its slot and its token, and gets a block.
		release := mustGrant(t, start(t.Context(), a))
		a.Observe(LaneLive, 429, headers(headerLimit, "11", headerReset, "60"))
		release()

		mustGrant(t, start(t.Context(), b))
		if got := b.blockedFor(); got != 0 {
			t.Errorf("account b is blocked for %s", got)
		}
		if got, want := b.quotas[readQuota].limiter.Limit(), perMinute(60); got != want {
			t.Errorf("rate of account b = %v, want %v", got, want)
		}
		if got := b.Stats(); got != (Stats{}) {
			t.Errorf("stats of account b = %+v, want zero", got)
		}
	})
}

func TestWaitsForBlockToEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, clock := newBudget(t, testConfig())
		b.Observe(LaneLive, 429, headers(headerReset, "30"))

		done := start(t.Context(), b)
		clock.advance(29 * time.Second)
		mustPending(t, done)
		clock.advance(time.Second)
		mustGrant(t, done)
	})
}

func TestWaiterSeesExtendedBlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, clock := newBudget(t, testConfig())
		b.Observe(LaneLive, 429, headers(headerReset, "10"))
		done := start(t.Context(), b)

		b.Observe(LaneLive, 429, headers(headerReset, "20"))
		clock.advance(10 * time.Second)
		mustPending(t, done)
		clock.advance(10 * time.Second)
		mustGrant(t, done)
	})
}

func TestCancel(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, b *Budget){
		"during a block": func(_ *testing.T, b *Budget) {
			b.Observe(LaneLive, 200, headers(headerRemaining, "0", headerReset, "30"))
		},
		"during a wait for a slot": func(t *testing.T, b *Budget) {
			mustGrant(t, start(t.Context(), b))
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := testConfig()
				cfg.MaxConcurrent = 1
				b, clock := newBudget(t, cfg)
				prepare(t, b)
				held := b.inFlight

				ctx, cancel := context.WithCancel(t.Context())
				done := start(ctx, b)
				mustPending(t, done)
				clock.advance(5 * time.Second)
				cancel()
				synctest.Wait()

				assertWaitError(t, mustReturn(t, done), context.Canceled, 0)
				if got := b.inFlight; got != held {
					t.Errorf("slots in use = %d, want %d", got, held)
				}
				want := Stats{Waits: 1, WaitTime: 5 * time.Second}
				if got := b.Stats(); got != want {
					t.Errorf("stats = %+v, want %+v", got, want)
				}
			})
		})
	}
}

func TestEndedContextConsumesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Burst = 1
		b, _ := newBudget(t, cfg)

		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		assertWaitError(t, mustReturn(t, start(ctx, b)), context.Canceled, 0)

		mustGrant(t, start(t.Context(), b))
	})
}

func TestFailsAtOnceWhenWaitPassesDeadline(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare func(t *testing.T, b *Budget)
		delay   time.Duration
	}{
		"block": {
			prepare: func(_ *testing.T, b *Budget) { b.Observe(LaneLive, 429, headers(headerReset, "30")) },
			delay:   30 * time.Second,
		},
		"block, with no free slot": {
			prepare: func(t *testing.T, b *Budget) {
				mustGrant(t, start(t.Context(), b))
				b.Observe(LaneLive, 429, headers(headerReset, "30"))
			},
			delay: 30 * time.Second,
		},
		"empty bucket": {
			prepare: func(t *testing.T, b *Budget) { mustGrant(t, start(t.Context(), b))() },
			delay:   time.Second,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := testConfig()
				cfg.MaxConcurrent, cfg.Burst = 1, 1
				b, clock := newBudget(t, cfg)
				tc.prepare(t, b)
				held := b.inFlight

				ctx, cancel := context.WithDeadline(t.Context(), clock.Now().Add(tc.delay-time.Millisecond))
				defer cancel()
				assertWaitError(t, mustReturn(t, start(ctx, b)), context.DeadlineExceeded, tc.delay)

				if got := b.inFlight; got != held {
					t.Errorf("slots in use = %d, want %d", got, held)
				}
				if got := b.Stats().Waits; got != 0 {
					t.Errorf("waits = %d, want 0", got)
				}
			})
		})
	}
}

func TestWaitsWhenDeadlineAllows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, clock := newBudget(t, testConfig())
		b.Observe(LaneLive, 429, headers(headerReset, "30"))

		ctx, cancel := context.WithDeadline(t.Context(), clock.Now().Add(time.Minute))
		defer cancel()
		done := start(ctx, b)
		clock.advance(30 * time.Second)
		mustGrant(t, done)
	})
}

func TestDeadlineEndsWaitForSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.MaxConcurrent = 1
		b, _ := newBudget(t, cfg)
		mustGrant(t, start(t.Context(), b))

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		// The receive lets the time of the bubble reach the deadline.
		assertWaitError(t, <-start(ctx, b), context.DeadlineExceeded, 0)
	})
}

func TestStats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, clock := newBudget(t, testConfig())
		mustGrant(t, start(t.Context(), b))()
		if got := b.Stats(); got != (Stats{}) {
			t.Fatalf("stats with no wait = %+v, want zero", got)
		}

		b.Observe(LaneLive, 429, headers(headerReset, "10"))
		done := start(t.Context(), b)
		b.Observe(LaneLive, 429, headers(headerReset, "20"))
		// One call that pauses two times is one wait.
		clock.advance(10 * time.Second)
		clock.advance(10 * time.Second)
		mustGrant(t, done)

		want := Stats{Waits: 1, WaitTime: 20 * time.Second, LimitHits: 2}
		if got := b.Stats(); got != want {
			t.Errorf("stats = %+v, want %+v", got, want)
		}
	})
}

func assertWaitError(t *testing.T, r result, reason error, delay time.Duration) {
	t.Helper()
	var waitErr *WaitError
	if !errors.As(r.err, &waitErr) {
		t.Fatalf("error = %v, want a *WaitError", r.err)
	}
	if !errors.Is(r.err, reason) || waitErr.Delay != delay {
		t.Errorf("error = %q (delay %s), want %v with delay %s", r.err, waitErr.Delay, reason, delay)
	}
	if r.release != nil {
		t.Error("release is not nil after an error")
	}
}
