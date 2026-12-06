package ratelimit

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestConcurrencyCap(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.MaxConcurrent, cfg.Burst = 2, 4
		b, _ := newBudget(t, cfg)

		first := mustGrant(t, start(t.Context(), b))
		second := mustGrant(t, start(t.Context(), b))
		third := start(t.Context(), b)
		mustPending(t, third)

		first()
		synctest.Wait()
		release := mustGrant(t, third)

		// A second call to an old release must not free the slot of another call.
		first()
		fourth := start(t.Context(), b)
		mustPending(t, fourth)
		second()
		synctest.Wait()
		mustGrant(t, fourth)()
		release()
	})
}

func TestAccountsAreIndependent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.Clock = newFakeClock()
		r := newRegistry(t, cfg)
		a, b := r.For("a"), r.For("b")

		if err := a.SetSchedule(oneShare(10)); err != nil {
			t.Fatal(err)
		}
		// Account a uses a slot and a token, and gets a block.
		release := mustGrant(t, start(t.Context(), a))
		a.Observe(LaneLive, 429, headers(headerLimit, "11", headerReset, "60"))
		release()

		mustGrant(t, start(t.Context(), b))
		if got := b.blockedFor(); got != 0 {
			t.Errorf("account b is blocked for %s", got)
		}
		if got, want := b.quotas[readQuota].limiter.Limit(), perMinute(15); got != want {
			t.Errorf("rate of account b = %v, want %v", got, want)
		}
		if got := b.Stats(); got != (Stats{}) {
			t.Errorf("stats of account b = %+v, want zero", got)
		}
		if a.usage().Starts[LaneLive] != 1 || b.usage().Starts[LaneLive] != 1 {
			t.Fatal("recent starts are not isolated by account")
		}
	})
}

func TestCancel(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, b *Budget){
		"during a block": func(_ *testing.T, b *Budget) {
			b.Observe(LaneLive, 200, headers(headerRemaining, "0", headerReset, "30"))
		},
		"during a wait for a slot": func(t *testing.T, b *Budget) {
			mustGrant(t, startInLane(t.Context(), b, LaneWrite))
			mustGrant(t, startInLane(t.Context(), b, LaneWrite))
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cfg := testConfig()
				cfg.MaxConcurrent = 2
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
