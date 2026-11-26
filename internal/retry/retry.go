// Package retry holds the backoff of the requests that the gateway sends again.
package retry

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// Policy bounds the retries of failures that can pass. The caller decides which
// failures can pass.
type Policy struct {
	// Attempts is the largest number of attempts that can fail in this way for
	// one operation. One means no retry.
	Attempts int
	// BaseDelay is the backoff before the first retry. It doubles for each
	// further retry.
	BaseDelay time.Duration
	// MaxDelay is the largest backoff.
	MaxDelay time.Duration
}

// Validate checks the ranges of the policy.
func (p Policy) Validate() error {
	switch {
	case p.Attempts < 1:
		return errors.New("retry: Attempts must be at least 1")
	case p.BaseDelay <= 0:
		return errors.New("retry: BaseDelay must be positive")
	case p.MaxDelay < p.BaseDelay:
		return errors.New("retry: MaxDelay must not be below BaseDelay")
	}
	return nil
}

// Backoff returns the pause after the given number of failures. Half of the
// exponential delay is fixed and half is random, so that callers that failed
// together do not retry together.
//
// jitter returns a duration from zero up to, but not including, its argument,
// which is positive. Nil selects a uniform random value.
func (p Policy) Backoff(failures int, jitter func(time.Duration) time.Duration) time.Duration {
	delay := p.BaseDelay
	for i := 1; i < failures && delay < p.MaxDelay; i++ {
		// Cap before the doubling can overflow.
		delay += min(delay, p.MaxDelay-delay)
	}
	random := delay / 2
	if random == 0 {
		return delay
	}
	if jitter == nil {
		jitter = rand.N[time.Duration]
	}
	return delay - random + jitter(random)
}

// Pause waits before the next attempt. It reports false when ctx ends, and at
// once when the wait would pass the deadline of ctx.
func Pause(ctx context.Context, d time.Duration) bool {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= d {
		return false
	}
	select {
	case <-time.After(d):
		return true
	case <-ctx.Done():
		return false
	}
}
