package proxy

import (
	"context"
	"errors"
	"time"
)

// RetryPolicy bounds the retries of failures that can pass: a limit response, a
// 5xx status and a transport error or timeout.
type RetryPolicy struct {
	// Attempts is the largest number of upstream attempts that can fail in
	// this way for one caller request. One means no retry.
	Attempts int
	// BaseDelay is the backoff before the first retry. It doubles for each
	// further retry.
	BaseDelay time.Duration
	// MaxDelay is the largest backoff. A longer Retry-After still applies.
	MaxDelay time.Duration
}

func (p RetryPolicy) validate() error {
	switch {
	case p.Attempts < 1:
		return errors.New("proxy: Retry.Attempts must be at least 1")
	case p.BaseDelay <= 0:
		return errors.New("proxy: Retry.BaseDelay must be positive")
	case p.MaxDelay < p.BaseDelay:
		return errors.New("proxy: Retry.MaxDelay must not be below Retry.BaseDelay")
	}
	return nil
}

// backoff returns the pause after the given number of failures. Half of the
// exponential delay is fixed and half is random, so that callers that failed
// together do not retry together.
func (p RetryPolicy) backoff(failures int, jitter func(time.Duration) time.Duration) time.Duration {
	delay := p.BaseDelay
	for i := 1; i < failures && delay < p.MaxDelay; i++ {
		// Cap before the doubling can overflow.
		delay += min(delay, p.MaxDelay-delay)
	}
	random := delay / 2
	if random == 0 {
		return delay
	}
	return delay - random + jitter(random)
}

// pause waits before the next attempt. It reports false when ctx ends, and at
// once when the wait would pass the deadline of ctx.
func pause(ctx context.Context, d time.Duration) bool {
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
