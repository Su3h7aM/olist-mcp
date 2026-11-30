package ratelimit

import (
	"context"
	"math"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type credentialKey struct {
	credentialID string
	accountID    string
}

type credentialBucket struct {
	mu      sync.Mutex
	limit   int
	limiter *rate.Limiter
}

// CredentialLimiter enforces an optional per-credential request rate per
// account, inside the account budget (D0041). It is safe for concurrent use.
type CredentialLimiter struct {
	clock Clock

	mu      sync.Mutex
	buckets map[credentialKey]*credentialBucket
}

// NewCredentialLimiter returns a limiter using clock, or the system clock when
// clock is nil.
func NewCredentialLimiter(clock Clock) *CredentialLimiter {
	if clock == nil {
		clock = systemClock{}
	}
	return &CredentialLimiter{
		clock:   clock,
		buckets: make(map[credentialKey]*credentialBucket),
	}
}

// Wait waits for one token for (credentialID, accountID) at perMinuteLimit
// requests per minute. A non-positive limit returns nil at once. When the wait
// would pass the deadline of ctx, Wait returns a *WaitError with Delay without
// waiting.
func (l *CredentialLimiter) Wait(ctx context.Context, credentialID, accountID string, perMinuteLimit int) error {
	if perMinuteLimit <= 0 {
		return nil
	}
	bucket := l.bucketFor(credentialID, accountID, perMinuteLimit)
	for {
		if err := l.checkWait(ctx, 0); err != nil {
			return err
		}
		delay := bucket.tryToken(l.clock.Now(), perMinuteLimit)
		if delay == 0 {
			return nil
		}
		if err := l.checkWait(ctx, delay); err != nil {
			return err
		}
		select {
		case <-l.clock.After(delay):
		case <-ctx.Done():
			return &WaitError{Err: ctx.Err()}
		}
	}
}

func (l *CredentialLimiter) bucketFor(credentialID, accountID string, perMinuteLimit int) *credentialBucket {
	key := credentialKey{credentialID: credentialID, accountID: accountID}
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = &credentialBucket{
			limit:   perMinuteLimit,
			limiter: rate.NewLimiter(perMinute(float64(perMinuteLimit)), 1),
		}
		l.buckets[key] = b
	}
	return b
}

func (b *credentialBucket) tryToken(now time.Time, perMinuteLimit int) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit != perMinuteLimit {
		b.limit = perMinuteLimit
		b.limiter.SetLimitAt(now, perMinute(float64(perMinuteLimit)))
	}
	if b.limiter.AllowN(now, 1) {
		return 0
	}
	missing := 1 - b.limiter.TokensAt(now)
	return time.Duration(math.Ceil(missing / float64(b.limiter.Limit()) * float64(time.Second)))
}

func (l *CredentialLimiter) checkWait(ctx context.Context, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return &WaitError{Err: err}
	}
	if deadline, ok := ctx.Deadline(); ok && l.clock.Now().Add(delay).After(deadline) {
		return &WaitError{Err: context.DeadlineExceeded, Delay: delay}
	}
	return nil
}
