package ratelimit

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Budget is the request budget of one account. It is safe for concurrent use.
type Budget struct {
	cfg   Config
	slots chan struct{} // one element for each request in flight

	// mu keeps the clock reads in order for the limiter and guards the fields
	// below it.
	mu           sync.Mutex
	limiter      *rate.Limiter
	blockedUntil time.Time
	stats        Stats
}

// Stats are the counters of one budget since its creation.
type Stats struct {
	// Waits is the number of Acquire calls that had to wait, with or without
	// success. A call counts when it returns.
	Waits uint64
	// WaitTime is the total time that those calls waited.
	WaitTime time.Duration
	// LimitHits is the number of limit responses that Observe saw.
	LimitHits uint64
}

// WaitError reports why Acquire gave no permission. errors.Is matches
// context.Canceled or context.DeadlineExceeded.
type WaitError struct {
	// Err is context.Canceled or context.DeadlineExceeded.
	Err error
	// Delay is the wait that the budget needed when that wait would pass the
	// deadline. It is zero when the context ended for a different reason.
	Delay time.Duration
}

func (e *WaitError) Error() string {
	if e.Delay > 0 {
		return fmt.Sprintf("ratelimit: a wait of %s would pass the deadline", e.Delay)
	}
	return "ratelimit: " + e.Err.Error()
}

func (e *WaitError) Unwrap() error { return e.Err }

// Acquire waits for permission to send one request to Olist: a free concurrency
// slot, no active block and one token. Call release when the response is
// complete, after Observe. More calls to release do nothing.
//
// The error is always a *WaitError. Acquire returns at once, without a wait,
// when the known wait would pass the deadline of ctx.
func (b *Budget) Acquire(ctx context.Context) (release func(), err error) {
	var waitStart time.Time // zero while the call did not wait
	defer func() { b.recordWait(waitStart) }()

	if err := b.takeSlot(ctx, &waitStart); err != nil {
		return nil, err
	}
	release = sync.OnceFunc(func() { <-b.slots })
	if err := b.takeToken(ctx, &waitStart); err != nil {
		release()
		return nil, err
	}
	return release, nil
}

// Stats returns a snapshot of the counters.
func (b *Budget) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

func (b *Budget) takeSlot(ctx context.Context, waitStart *time.Time) error {
	// A block that passes the deadline fails now, not after the queue.
	if err := b.checkWait(ctx, b.blockedFor()); err != nil {
		return err
	}
	select {
	case b.slots <- struct{}{}:
		return nil
	default:
	}
	b.startWait(waitStart)
	select {
	case b.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return &WaitError{Err: ctx.Err()}
	}
}

func (b *Budget) takeToken(ctx context.Context, waitStart *time.Time) error {
	for {
		// A context that ended must not consume a token.
		if err := b.checkWait(ctx, 0); err != nil {
			return err
		}
		delay := b.tryToken()
		if delay == 0 {
			return nil
		}
		if err := b.checkWait(ctx, delay); err != nil {
			return err
		}
		b.startWait(waitStart)
		// Check again after the pause: Observe can extend the block, and
		// other callers compete for the token.
		select {
		case <-b.cfg.Clock.After(delay):
		case <-ctx.Done():
			return &WaitError{Err: ctx.Err()}
		}
	}
}

// checkWait returns the reason not to start a wait of the given length.
func (b *Budget) checkWait(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return &WaitError{Err: err}
	}
	if deadline, ok := ctx.Deadline(); ok && b.cfg.Clock.Now().Add(delay).After(deadline) {
		return &WaitError{Err: context.DeadlineExceeded, Delay: delay}
	}
	return nil
}

// tryToken consumes one token if the account can send now, and returns zero.
// If not, it returns the time to wait before the next try.
func (b *Budget) tryToken() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.cfg.Clock.Now()
	if blocked := b.blockedUntil.Sub(now); blocked > 0 {
		return blocked
	}
	if b.limiter.AllowN(now, 1) {
		return 0
	}
	missing := 1 - b.limiter.TokensAt(now)
	return time.Duration(math.Ceil(missing / float64(b.limiter.Limit()) * float64(time.Second)))
}

// blockedFor returns the time left in the current block, or zero.
func (b *Budget) blockedFor() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return max(b.blockedUntil.Sub(b.cfg.Clock.Now()), 0)
}

func (b *Budget) startWait(start *time.Time) {
	if start.IsZero() {
		*start = b.cfg.Clock.Now()
	}
}

func (b *Budget) recordWait(start time.Time) {
	if start.IsZero() {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stats.Waits++
	b.stats.WaitTime += b.cfg.Clock.Now().Sub(start)
}
