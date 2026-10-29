// Package ratelimit provides a window read budget for one Olist account.
//
// Each Limiter belongs to exactly one account; callers create one per
// account. The limiter performs no network calls and keeps no goroutines.
// State lives in memory only, so a restart begins with an empty window.
//
// Olist reports its quota in every response (X-RateLimit-Limit,
// X-RateLimit-Remaining and X-RateLimit-Reset). The daemon as a whole must
// stay within its share of the advertised limit, counting use by other apps
// on the same account, so feed each response to Observe and each 429 to
// NoteRateLimited. Before any observation the configured fallback applies.
//
// The share follows a daily schedule in America/Sao_Paulo: background reads
// aim at the day target from 06:00 to 18:00 and the night target otherwise,
// while on-demand (agent) reads may use the period's ceiling. The learned
// header limit stays the source of truth; the schedule only splits it.
package ratelimit

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const (
	// DefaultFallback is the per-minute limit used before Olist's first
	// quota report, and when the configured fallback is unset.
	DefaultFallback = 60
	// DefaultDayTarget is the background share of the advertised limit
	// from 06:00 to 18:00 in America/Sao_Paulo, when
	// rate_limit_percent_day is unset.
	DefaultDayTarget = 50
	// DefaultNightTarget is the background share of the advertised limit
	// from 18:00 to 06:00 in America/Sao_Paulo, when
	// rate_limit_percent_night is unset.
	DefaultNightTarget = 80
	// dayCeilingPercent caps agent-driven reads from 06:00 to 18:00 in
	// America/Sao_Paulo. It is fixed: only the background target is
	// configurable.
	dayCeilingPercent = 60
	// nightCeilingPercent caps agent-driven reads from 18:00 to 06:00 in
	// America/Sao_Paulo. It is fixed: only the background target is
	// configurable.
	nightCeilingPercent = 90
	// saoPaulo is the IANA zone the schedule is computed in. The period
	// comes from the zone, never from the server clock's offset.
	saoPaulo = "America/Sao_Paulo"
	// agentWindow is how long one on-demand read holds the agent reserve.
	agentWindow = 2 * time.Minute
	// minSpacing keeps background reads apart even when the target would
	// allow a burst: Olist has answered a one-second burst cap before.
	minSpacing = time.Second
	// baseWindow is Olist's fixed quota window when no reset was observed.
	baseWindow = time.Minute
)

// Option configures a Limiter.
type Option func(*Limiter)

// WithOnLimitLearned calls fn the first time Olist's limit is observed and
// whenever it changes. There is no callback by default.
func WithOnLimitLearned(fn func(limit int)) Option {
	return func(l *Limiter) { l.onLimitLearned = fn }
}

// DeniedError reports that an on-demand read would exceed the shared budget.
// It carries how long until the window resets, so the agent knows when to
// try again. Background reads never see it: they wait out the window instead.
type DeniedError struct {
	// RetryAfter is how long until the window resets.
	RetryAfter time.Duration
}

func (e *DeniedError) Error() string {
	return fmt.Sprintf("olist read budget exhausted; retry in %s", e.RetryAfter.Round(time.Second))
}

// ThrottleRetryAfter lets olist.RetryAfter map a denial to an agent-facing
// wait without either package importing the other.
func (e *DeniedError) ThrottleRetryAfter() time.Duration { return e.RetryAfter }

// Limiter enforces one account's share of Olist's per-minute read quota.
//
// The learned limit L is the most recent X-RateLimit-Limit for the account,
// or the configured fallback before any observation. The period's ceiling is
// the agent-facing share of L; the background target is the smaller,
// configurable share. External use (other apps on the account) counts against
// the same window, so a background read is allowed only while its own use
// plus the observed use stays within the target (or the ceiling when no
// agent is active), and an on-demand read only while it stays within the
// ceiling.
type Limiter struct {
	mu             sync.Mutex
	fallback       int
	day            int
	night          int
	loc            *time.Location
	clock          clock
	onLimitLearned func(limit int)

	learned      bool
	learnedLimit int

	hasObs       bool
	obsLimit     int
	obsRemaining int
	obsReset     int // seconds until the window resets
	obsAt        time.Time

	own            []time.Time // grant times, ascending
	anchor         time.Time   // rolling-window anchor before any observation
	lastOnDemand   time.Time
	lastBackground time.Time
	blockedUntil   time.Time // a 429 spent the window until this time
}

// New creates a limiter for one account. A zero fallbackLimit means
// DefaultFallback; a zero dayTarget means DefaultDayTarget; a zero
// nightTarget means DefaultNightTarget. A negative fallback, a day target
// outside 10 to 60, or a night target outside 10 to 90 is rejected, as is an
// unloadable schedule zone.
func New(fallbackLimit, dayTarget, nightTarget int, opts ...Option) (*Limiter, error) {
	return newLimiter(fallbackLimit, dayTarget, nightTarget, realClock{}, opts...)
}

func newLimiter(fallbackLimit, dayTarget, nightTarget int, c clock, opts ...Option) (*Limiter, error) {
	if fallbackLimit == 0 {
		fallbackLimit = DefaultFallback
	}
	if dayTarget == 0 {
		dayTarget = DefaultDayTarget
	}
	if nightTarget == 0 {
		nightTarget = DefaultNightTarget
	}
	if fallbackLimit < 0 {
		return nil, fmt.Errorf("fallback limit must be positive, got %d", fallbackLimit)
	}
	if dayTarget < 10 || dayTarget > 60 {
		return nil, fmt.Errorf("day target percent must be between 10 and 60, got %d", dayTarget)
	}
	if nightTarget < 10 || nightTarget > 90 {
		return nil, fmt.Errorf("night target percent must be between 10 and 90, got %d", nightTarget)
	}
	loc, err := time.LoadLocation(saoPaulo)
	if err != nil {
		return nil, fmt.Errorf("load schedule zone %s: %w", saoPaulo, err)
	}
	l := &Limiter{fallback: fallbackLimit, day: dayTarget, night: nightTarget, loc: loc, clock: c, anchor: c.now()}
	for _, opt := range opts {
		opt(l)
	}
	return l, nil
}

// Observe records one quota report for the account: the parsed
// X-RateLimit-Limit, X-RateLimit-Remaining and X-RateLimit-Reset of a
// response, with when the response arrived. Invalid reports are ignored.
// The first valid report and every limit change call OnLimitLearned.
func (l *Limiter) Observe(limit, remaining, resetSeconds int, at time.Time) {
	if limit <= 0 || remaining < 0 || resetSeconds < 0 || at.IsZero() {
		return
	}
	l.mu.Lock()
	l.hasObs = true
	l.obsLimit, l.obsRemaining, l.obsReset, l.obsAt = limit, remaining, resetSeconds, at
	changed := !l.learned || limit != l.learnedLimit
	l.learned, l.learnedLimit = true, limit
	hook := l.onLimitLearned
	l.mu.Unlock()
	if changed && hook != nil {
		hook(limit)
	}
}

// NoteRateLimited records a 429 from Olist: our share of the window is spent
// until it resets. A reset shorter than a second still blocks background
// reads for a second, so a burst cap cannot spin the sync.
func (l *Limiter) NoteRateLimited(reset time.Duration) {
	if reset < time.Second {
		reset = time.Second
	}
	now := l.clock.now()
	l.mu.Lock()
	if until := now.Add(reset); until.After(l.blockedUntil) {
		l.blockedUntil = until
	}
	l.mu.Unlock()
}

// Limit reports the currently learned limit, or the fallback before any
// quota report arrived.
func (l *Limiter) Limit() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.learned {
		return l.learnedLimit
	}
	return l.fallback
}

// Wait blocks until a read may proceed under the budget, then records it.
//
// A background read (onDemand false) waits for its pacing interval and for
// the window to reset, and returns ctx.Err() if the context ends first; a
// cancelled wait consumes no budget. An on-demand read never waits: it
// either proceeds at once or returns a *DeniedError carrying the time until
// the window resets, which olist.RetryAfter understands.
func (l *Limiter) Wait(ctx context.Context, onDemand bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if onDemand {
		return l.waitOnDemand()
	}
	for {
		l.mu.Lock()
		now := l.clock.now()
		l.pruneLocked(now)
		ceiling, reserve, used, windowEnd, interval := l.budgetLocked(now)
		var wait time.Duration
		var ok bool
		if now.Before(l.blockedUntil) && now.Before(windowEnd) {
			// A 429 spent the window: hold background reads until it
			// resets (at least a second), then re-check the budget.
			wait = l.blockedUntil.Sub(now)
			if wend := windowEnd.Sub(now); wend < wait {
				wait = wend
			}
			ok = true
		} else {
			wait, ok = l.backgroundWaitLocked(now, ceiling, reserve, used, windowEnd, interval)
		}
		if !ok {
			l.grantLocked(now, false)
			l.mu.Unlock()
			return nil
		}
		l.mu.Unlock()
		if wait <= 0 {
			wait = time.Second
		}
		if err := l.clock.wait(ctx, wait); err != nil {
			return err
		}
	}
}

func (l *Limiter) waitOnDemand() error {
	l.mu.Lock()
	now := l.clock.now()
	l.pruneLocked(now)
	ceiling, _, used, windowEnd, _ := l.budgetLocked(now)
	if used+1 <= ceiling {
		l.grantLocked(now, true)
		l.mu.Unlock()
		return nil
	}
	wait := windowEnd.Sub(now)
	if l.blockedUntil.After(now) && l.blockedUntil.Sub(now) < wait {
		wait = l.blockedUntil.Sub(now)
	}
	l.mu.Unlock()
	if wait < time.Second {
		wait = time.Second
	}
	return &DeniedError{RetryAfter: ceilSecond(wait)}
}

func ceilSecond(d time.Duration) time.Duration {
	return (d + time.Second - 1) / time.Second * time.Second
}

// backgroundWaitLocked returns how long a background read must wait, or
// ok=false when it may proceed now. Caller must hold l.mu.
func (l *Limiter) backgroundWaitLocked(now time.Time, ceiling, reserve, used int, windowEnd time.Time, interval time.Duration) (wait time.Duration, ok bool) {
	if ceiling-reserve < 1 {
		// The agent reserve leaves no room for background reads; wait for
		// the reserve to lapse.
		return l.lastOnDemand.Add(agentWindow).Sub(now), true
	}
	if used+1 > ceiling-reserve {
		return windowEnd.Sub(now), true
	}
	if !l.lastBackground.IsZero() {
		if elapsed := now.Sub(l.lastBackground); elapsed < interval {
			return interval - elapsed, true
		}
	}
	return 0, false
}

// budgetLocked computes the period ceiling, the agent reserve, the used
// count U, the end of the current window and the background pacing interval.
// Caller must hold l.mu.
func (l *Limiter) budgetLocked(now time.Time) (ceiling, reserve, used int, windowEnd time.Time, interval time.Duration) {
	limit := l.fallback
	if l.learned {
		limit = l.learnedLimit
	}
	targetPct, ceilingPct := l.scheduleLocked(now)
	ceiling = (limit*ceilingPct + 99) / 100
	target := (limit*targetPct + 99) / 100
	if !l.lastOnDemand.IsZero() && now.Sub(l.lastOnDemand) < agentWindow {
		reserve = ceiling - target
		if reserve < 0 {
			reserve = 0
		}
	}
	w := l.windowLocked()
	if l.hasObs && now.Before(l.obsAt.Add(w)) {
		others := l.obsLimit - l.obsRemaining
		if others < 0 {
			others = 0
		}
		used = others + l.countSinceLocked(l.obsAt)
		windowEnd = l.obsAt.Add(w)
	} else {
		anchor := l.anchor
		if l.hasObs {
			anchor = l.obsAt.Add(w)
		}
		start := anchor
		if now.After(anchor) {
			start = anchor.Add(now.Sub(anchor).Truncate(w))
		}
		used = l.countSinceLocked(start)
		windowEnd = start.Add(w)
	}
	if now.Before(l.blockedUntil) && now.Before(windowEnd) {
		// A 429 spent the whole window.
		used = limit
	}
	interval = minSpacing
	if ceiling-reserve > 0 {
		if pace := w / time.Duration(ceiling-reserve); pace > interval {
			interval = pace
		}
	}
	return ceiling, reserve, used, windowEnd, interval
}

// scheduleLocked returns the background target and the agent ceiling for the
// current period: 06:00 to 18:00 in America/Sao_Paulo is day, the rest is
// night. Caller must hold l.mu.
func (l *Limiter) scheduleLocked(now time.Time) (targetPct, ceilingPct int) {
	if h := now.In(l.loc).Hour(); h >= 6 && h < 18 {
		return l.day, dayCeilingPercent
	}
	return l.night, nightCeilingPercent
}

// windowLocked returns the quota window duration: the observed reset when
// present, else the fixed minute. Caller must hold l.mu.
func (l *Limiter) windowLocked() time.Duration {
	if l.hasObs && l.obsReset > 0 {
		return time.Duration(l.obsReset) * time.Second
	}
	return baseWindow
}

// countSinceLocked counts grants at or after since. Caller must hold l.mu.
func (l *Limiter) countSinceLocked(since time.Time) int {
	n := 0
	for i := len(l.own) - 1; i >= 0; i-- {
		if l.own[i].Before(since) {
			break
		}
		n++
	}
	return n
}

// pruneLocked drops grants the budget can no longer count. Caller must hold l.mu.
func (l *Limiter) pruneLocked(now time.Time) {
	cutoff := now.Add(-l.windowLocked())
	i := 0
	for i < len(l.own) && l.own[i].Before(cutoff) {
		i++
	}
	if i > 0 {
		l.own = append(l.own[:0], l.own[i:]...)
	}
}

// grantLocked records one granted read. Caller must hold l.mu.
func (l *Limiter) grantLocked(now time.Time, onDemand bool) {
	l.own = append(l.own, now)
	if onDemand {
		l.lastOnDemand = now
	} else {
		l.lastBackground = now
	}
}

type clock interface {
	now() time.Time
	wait(ctx context.Context, d time.Duration) error
}

type realClock struct{}

func (realClock) now() time.Time { return time.Now() }

func (realClock) wait(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
