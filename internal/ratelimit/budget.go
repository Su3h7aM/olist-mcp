package ratelimit

import (
	"container/list"
	"context"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"golang.org/x/time/rate"
)

// Budget is the request budget of one account. It is safe for concurrent use.
type Budget struct {
	cfg Config

	mu           sync.Mutex
	quotas       [quotaCount]minuteQuota
	starts       [OlistShortLimit * int(window/time.Second)]requestStart
	nextStart    int
	inFlight     int
	blockedUntil time.Time
	queues       [laneCount]list.List
	sequence     uint64
	timer        Timer
	wakeAt       time.Time
	wakeID       uint64
	stats        Stats
}

type minuteQuota struct {
	limiter      *rate.Limiter
	blockedUntil time.Time
	reported     uint64
	ceiling      int
	percent      int
}

type requestStart struct {
	at   time.Time
	lane Lane
}

func (q *minuteQuota) effectiveRate(reserve int) int {
	base := q.reported
	if base == 0 {
		base = uint64(q.ceiling)
	}
	percent := uint64(q.percent)
	share := (base/100)*percent + (base%100)*percent/100
	if q.reported != 0 {
		share = min(share, base-min(base, uint64(reserve)))
	}
	return int(max(1, min(uint64(q.ceiling), share)))
}

func (q *minuteQuota) updateRate(now time.Time, reserve int) {
	limit := perMinute(q.effectiveRate(reserve))
	if q.limiter.Limit() != limit {
		q.limiter.SetLimitAt(now, limit)
	}
}

type waiter struct {
	ctx      context.Context
	lane     Lane
	sequence uint64
	queued   *list.Element
	done     chan struct{}
	err      error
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
// slot, no active block and capacity in every limit for lane. Call release when the response is
// complete, after Observe. More calls to release do nothing.
//
// Waited is the time spent in the queue, including an unsuccessful wait.
// An unsuccessful wait returns a *WaitError. Acquire returns at once
// when the known wait would pass the deadline of ctx.
func (b *Budget) Acquire(ctx context.Context, lane Lane) (release func(), waited time.Duration, err error) {
	if lane >= laneCount {
		return nil, 0, fmt.Errorf("ratelimit: invalid lane %d", lane)
	}
	b.mu.Lock()
	now := b.cfg.Clock.Now()
	if err := checkWait(ctx, now, b.delay(lane, now)); err != nil {
		b.mu.Unlock()
		return nil, 0, err
	}
	w := waiter{ctx: ctx, lane: lane, sequence: b.sequence, done: make(chan struct{})}
	b.sequence++
	w.queued = b.queues[lane].PushBack(&w)
	b.dispatch(now)
	waits := w.queued != nil
	b.mu.Unlock()

	if waits {
		select {
		case <-w.done:
		case <-ctx.Done():
			b.mu.Lock()
			if w.queued != nil {
				b.finish(&w, &WaitError{Err: ctx.Err()})
				b.dispatch(b.cfg.Clock.Now())
			}
			b.mu.Unlock()
		}
		b.mu.Lock()
		b.stats.Waits++
		waited = max(0, b.cfg.Clock.Now().Sub(now))
		b.stats.WaitTime += waited
		b.mu.Unlock()
	}
	if w.err != nil {
		return nil, waited, w.err
	}
	return sync.OnceFunc(b.release), waited, nil
}

// Stats returns a snapshot of the counters.
func (b *Budget) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

type LaneUsage [laneCount]int

// RecentStarts counts grants per lane during the last minute.
func (b *Budget) RecentStarts() LaneUsage {
	b.mu.Lock()
	defer b.mu.Unlock()
	var counts LaneUsage
	cutoff := b.cfg.Clock.Now().Add(-window)
	for offset := 1; offset <= len(b.starts); offset++ {
		start := b.starts[(b.nextStart+len(b.starts)-offset)%len(b.starts)]
		if start.at.IsZero() || !start.at.After(cutoff) {
			break
		}
		counts[start.lane]++
	}
	return counts
}

// SetShare changes both rates without clearing blocks, tokens or queued work.
func (b *Budget) SetShare(share accounts.BudgetShare) error {
	if !accounts.ValidBudgetPercent(share.ReadPercent) || !accounts.ValidBudgetPercent(share.WritePercent) {
		return fmt.Errorf("ratelimit: share must be between 1 and 100 percent")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.cfg.Clock.Now()
	for kind, percent := range [quotaCount]int{share.ReadPercent, share.WritePercent} {
		b.quotas[kind].percent = percent
		b.quotas[kind].updateRate(now, b.cfg.Reserve)
	}
	b.dispatch(now)
	return nil
}

func (b *Budget) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inFlight--
	b.dispatch(b.cfg.Clock.Now())
}

// dispatch grants the slot and all tokens together. Its caller holds mu.
func (b *Budget) dispatch(now time.Time) {
	for b.inFlight < b.cfg.MaxConcurrent {
		var next *waiter
		var wakeAt time.Time
		priority := laneCount
		for lane := range laneCount {
			if lane.priority() > priority {
				break
			}
			if lane == LaneSync && b.inFlight >= b.cfg.MaxConcurrent-clientReserve {
				break
			}
			for front := b.queues[lane].Front(); front != nil; front = b.queues[lane].Front() {
				w := front.Value.(*waiter)
				delay := b.delay(lane, now)
				if err := checkWait(w.ctx, now, delay); err != nil {
					b.finish(w, err)
					continue
				}
				priority = lane.priority()
				if delay > 0 {
					if at := now.Add(delay); wakeAt.IsZero() || at.Before(wakeAt) {
						wakeAt = at
					}
				} else if next == nil || w.sequence < next.sequence {
					next = w
				}
				break
			}
		}
		if next == nil {
			b.setWake(wakeAt)
			return
		}
		if err := next.ctx.Err(); err != nil {
			b.finish(next, &WaitError{Err: err})
			continue
		}
		b.quotas[next.lane.quota()].limiter.AllowN(now, 1)
		b.starts[b.nextStart] = requestStart{at: now, lane: next.lane}
		b.nextStart = (b.nextStart + 1) % len(b.starts)
		b.inFlight++
		b.finish(next, nil)
	}
	b.setWake(time.Time{})
}

func (b *Budget) finish(w *waiter, err error) {
	b.queues[w.lane].Remove(w.queued)
	w.queued = nil
	w.err = err
	close(w.done)
}

func (b *Budget) setWake(at time.Time) {
	if at.Equal(b.wakeAt) {
		return
	}
	if b.timer != nil {
		b.timer.Stop()
		b.timer = nil
	}
	b.wakeAt = at
	b.wakeID++
	if at.IsZero() {
		return
	}
	id := b.wakeID
	b.timer = b.cfg.Clock.AfterFunc(at.Sub(b.cfg.Clock.Now()), func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if id == b.wakeID {
			b.wakeAt, b.timer = time.Time{}, nil
			b.dispatch(b.cfg.Clock.Now())
		}
	})
}

func checkWait(ctx context.Context, now time.Time, delay time.Duration) error {
	if err := ctx.Err(); err != nil {
		return &WaitError{Err: err}
	}
	if deadline, ok := ctx.Deadline(); ok && now.Add(delay).After(deadline) {
		return &WaitError{Err: context.DeadlineExceeded, Delay: delay}
	}
	return nil
}

func (b *Budget) delay(lane Lane, now time.Time) time.Duration {
	quota := &b.quotas[lane.quota()]
	blocked := max(b.blockedUntil.Sub(now), quota.blockedUntil.Sub(now))
	short := b.starts[(b.nextStart+len(b.starts)-OlistShortLimit)%len(b.starts)].at.Add(time.Second).Sub(now)
	tokens := 1
	if lane == LaneSync {
		tokens += clientReserve
	}
	return max(blocked, short, tokenDelay(quota.limiter, now, tokens))
}

func tokenDelay(limiter *rate.Limiter, now time.Time, tokens int) time.Duration {
	missing := float64(tokens) - limiter.TokensAt(now)
	if missing <= 0 {
		return 0
	}
	return time.Duration(math.Ceil(missing / float64(limiter.Limit()) * float64(time.Second)))
}
