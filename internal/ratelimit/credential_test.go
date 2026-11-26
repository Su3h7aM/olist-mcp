package ratelimit

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestCredentialLimiterThrottlesAndIsolates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := newFakeClock()
		limiter := NewCredentialLimiter(clock)
		ctx := context.Background()

		// Non-positive rate is unlimited.
		if err := limiter.Wait(ctx, "cred-1", "acc-1", 0); err != nil {
			t.Fatalf("unlimited wait: %v", err)
		}

		// 60 rpm = 1 request/second with burst 1.
		if err := limiter.Wait(ctx, "cred-1", "acc-1", 60); err != nil {
			t.Fatalf("first wait: %v", err)
		}

		// Other credential on same account and same credential on other account pass at once.
		if err := limiter.Wait(ctx, "cred-2", "acc-1", 60); err != nil {
			t.Fatalf("other credential: %v", err)
		}
		if err := limiter.Wait(ctx, "cred-1", "acc-2", 60); err != nil {
			t.Fatalf("other account: %v", err)
		}

		// Second request on (cred-1, acc-1) with short deadline fails immediately with WaitError.
		shortCtx, cancel := context.WithDeadline(ctx, clock.Now().Add(500*time.Millisecond))
		defer cancel()
		err := limiter.Wait(shortCtx, "cred-1", "acc-1", 60)
		var waitErr *WaitError
		if !errors.As(err, &waitErr) || !errors.Is(err, context.DeadlineExceeded) || waitErr.Delay < 900*time.Millisecond {
			t.Fatalf("short deadline err = %v, want WaitError with ~1s delay", err)
		}

		// Waiting succeeds once the clock advances 1 second.
		done := make(chan error, 1)
		go func() {
			done <- limiter.Wait(ctx, "cred-1", "acc-1", 60)
		}()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("returned early: %v", err)
		default:
		}
		clock.advance(time.Second)
		if err := <-done; err != nil {
			t.Fatalf("after 1s: %v", err)
		}
	})
}

func TestCredentialLimiterDynamicRateUpdate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		clock := newFakeClock()
		limiter := NewCredentialLimiter(clock)
		ctx := context.Background()

		if err := limiter.Wait(ctx, "cred-1", "acc-1", 60); err != nil {
			t.Fatal(err)
		}
		// Raise rate to 120 rpm: after 500ms at 60rpm (0.5 token), changing to
		// 120rpm (2/s) needs 250ms more for the remaining 0.5 token.
		clock.advance(500 * time.Millisecond)
		done := make(chan error, 1)
		go func() {
			done <- limiter.Wait(ctx, "cred-1", "acc-1", 120)
		}()
		synctest.Wait()
		clock.advance(250 * time.Millisecond)
		if err := <-done; err != nil {
			t.Fatalf("after dynamic rate increase: %v", err)
		}
	})
}
