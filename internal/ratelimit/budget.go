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

	// percent is the share in effect, for both quotas. It follows schedule
	// through shareTimer, which fires at each boundary of the schedule.
	percent    int
	timeline   accounts.Timeline
	shareTimer Timer
	shareID    uint64
}

type minuteQuota struct {
	limiter      *rate.Limiter
	blockedUntil time.Time
	reported     uint64
}

type requestStart struct {
	at   time.Time
	lane Lane
}

func (q *minuteQuota) effectiveRate(percent int) float64 {
	base := q.reported
	if base == 0 {
		base = olistBaseLimit
	}
	return float64(base) * float64(percent) / 100
}

func (q *minuteQuota) updateRate(now time.Time, percent int) {
	limit := perMinute(q.effectiveRate(percent))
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

// LimitBlock returns the time that remains of a known block of lane: the block
// that a limit response set on the account, or a spent minute quota of the lane
// with a known reset. It is zero without such a block.
func (b *Budget) LimitBlock(lane Lane) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	return max(b.blocked(lane, b.cfg.Clock.Now()), 0)
}

// Stats returns a snapshot of the counters.
func (b *Budget) Stats() Stats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

type LaneUsage [laneCount]int

func (b *Budget) usage() BudgetUsage {
	b.mu.Lock()
	defer b.mu.Unlock()
	usage := BudgetUsage{Percent: b.percent}
	if q := &b.quotas[readQuota]; q.reported != 0 {
		usage.ReadPerMinute = q.effectiveRate(b.percent)
	}
	if q := &b.quotas[writeQuota]; q.reported != 0 {
		usage.WritePerMinute = q.effectiveRate(b.percent)
	}
	cutoff := b.cfg.Clock.Now().Add(-window)
	for offset := 1; offset <= len(b.starts); offset++ {
		start := b.starts[(b.nextStart+len(b.starts)-offset)%len(b.starts)]
		if start.at.IsZero() || !start.at.After(cutoff) {
			break
		}
		usage.Starts[start.lane]++
	}
	return usage
}

// SetSchedule sets the weekly share of the account. A nil schedule uses
// the default share. The rates change now and at each boundary of the
// schedule, without clearing blocks, tokens or queued work.
func (b *Budget) SetSchedule(schedule *accounts.Schedule) error {
	timeline, err := schedule.Expand()
	if err != nil {
		return fmt.Errorf("ratelimit: %w", err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.timeline = timeline
	b.applyShare(b.cfg.Clock.Now())
	return nil
}

// applyShare takes the share in effect at now from the schedule, changes the
// rates and plans the next boundary. Its caller holds mu.
func (b *Budget) applyShare(now time.Time) {
	var next time.Time
	b.percent = b.cfg.DefaultPercent
	if len(b.timeline) > 0 {
		b.percent, next = b.timeline.At(now)
	}
	for kind := range b.quotas {
		b.quotas[kind].updateRate(now, b.percent)
	}
	b.shareID++
	if b.shareTimer != nil {
		b.shareTimer.Stop()
		b.shareTimer = nil
	}
	if !next.IsZero() {
		id := b.shareID
		b.shareTimer = b.cfg.Clock.AfterFunc(next.Sub(now), func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if id == b.shareID {
				b.applyShare(b.cfg.Clock.Now())
			}
		})
	}
	b.dispatch(now)
}

func (b *Budget) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.inFlight--
	b.dispatch(b.cfg.Clock.Now())
}

// dispatch grants the slot and all tokens together. Its caller holds mu.
func (b *Budget) dispatch(now time.Time) {
	// A new block fails a waiter that cannot wait for it at once, also when no
	// slot is free for its lane.
	for lane := range laneCount {
		b.front(lane, now)
	}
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
			if w, delay := b.front(lane, now); w != nil {
				priority = lane.priority()
				if delay > 0 {
					if at := now.Add(delay); wakeAt.IsZero() || at.Before(wakeAt) {
						wakeAt = at
					}
				} else if next == nil || w.sequence < next.sequence {
					next = w
				}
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

// front returns the first waiter of lane that can still wait, and its delay. It
// fails each waiter before that one. Its caller holds mu.
func (b *Budget) front(lane Lane, now time.Time) (*waiter, time.Duration) {
	for element := b.queues[lane].Front(); element != nil; element = b.queues[lane].Front() {
		w := element.Value.(*waiter)
		delay := b.delay(lane, now)
		err := checkWait(w.ctx, now, delay)
		if err == nil {
			return w, delay
		}
		b.finish(w, err)
	}
	return nil, 0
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
	short := b.starts[(b.nextStart+len(b.starts)-OlistShortLimit)%len(b.starts)].at.Add(time.Second).Sub(now)
	return max(b.blocked(lane, now), short, tokenDelay(b.quotas[lane.quota()].limiter, now, lane.tokens()))
}

// blocked is the time that remains of the account block or of the block of the
// minute quota of lane. Its caller holds mu.
func (b *Budget) blocked(lane Lane, now time.Time) time.Duration {
	return max(b.blockedUntil.Sub(now), b.quotas[lane.quota()].blockedUntil.Sub(now))
}

// tokens is the number of quota tokens that a request of the lane needs. The
// sync lane leaves the client reserve for client traffic.
func (lane Lane) tokens() int {
	if lane == LaneSync {
		return 1 + clientReserve
	}
	return 1
}

func tokenDelay(limiter *rate.Limiter, now time.Time, tokens int) time.Duration {
	missing := float64(tokens) - limiter.TokensAt(now)
	if missing <= 0 {
		return 0
	}
	return time.Duration(math.Ceil(missing / float64(limiter.Limit()) * float64(time.Second)))
}
