package ratelimit

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

// fakeClock moves only when a test calls advance. The tests run in synctest
// bubbles, so synctest.Wait tells when each goroutine is parked.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*fakeTimer
}

type fakeTimer struct {
	clock *fakeClock
	at    time.Time
	fn    func()
}

func (timer *fakeTimer) Stop() bool {
	clock := timer.clock
	clock.mu.Lock()
	defer clock.mu.Unlock()
	if index := slices.Index(clock.timers, timer); index >= 0 {
		clock.timers = slices.Delete(clock.timers, index, index+1)
		return true
	}
	return false
}

// newFakeClock starts at the time of the bubble, which context deadlines use.
func newFakeClock() *fakeClock { return &fakeClock{now: time.Now()} }

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) After(d time.Duration) <-chan time.Time {
	c := make(chan time.Time, 1)
	f.AfterFunc(d, func() { c <- f.Now() })
	return c
}

func (f *fakeClock) AfterFunc(d time.Duration, fn func()) Timer {
	f.mu.Lock()
	defer f.mu.Unlock()
	timer := &fakeTimer{clock: f, at: f.now.Add(d), fn: fn}
	f.timers = append(f.timers, timer)
	return timer
}

// advance moves the clock, fires the timers that are due and waits until all
// goroutines are parked again.
func (f *fakeClock) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	pending := f.timers[:0]
	var due []func()
	for _, timer := range f.timers {
		if timer.at.After(f.now) {
			pending = append(pending, timer)
			continue
		}
		due = append(due, timer.fn)
	}
	clear(f.timers[len(pending):])
	f.timers = pending
	f.mu.Unlock()
	for _, fn := range due {
		fn()
	}
	synctest.Wait()
}

// testConfig gives one token each second, so that expected waits are exact.
func testConfig() Config {
	return Config{DefaultPercent: 50, Burst: 2, MaxConcurrent: 4, MaxBlock: 5 * time.Minute}
}

func newRegistry(t *testing.T, cfg Config) *Registry {
	t.Helper()
	r, err := NewRegistry(cfg)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	return r
}

// newBudget returns the budget of one account on a fake clock. Call it only in
// a synctest bubble.
func newBudget(t *testing.T, cfg Config) (*Budget, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	cfg.Clock = clock
	budget := newRegistry(t, cfg).For("empresa_01")
	if err := budget.SetSchedule(oneShare(100)); err != nil {
		t.Fatal(err)
	}
	budget.Observe(LaneLive, http.StatusOK, headers(headerLimit, "60"))
	budget.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "30"))
	return budget, clock
}

// oneShare is a schedule with one share for the whole week.
func oneShare(percent int) accounts.Schedule {
	return accounts.Schedule{{Days: accounts.AllWeekdays, Percent: percent}}
}

// headers builds response headers from name and value pairs.
func headers(pairs ...string) http.Header {
	h := make(http.Header)
	for i := 0; i < len(pairs); i += 2 {
		h.Set(pairs[i], pairs[i+1])
	}
	return h
}

type result struct {
	release func()
	waited  time.Duration
	err     error
}

// start calls Acquire in a goroutine and waits until it returns or parks.
func start(ctx context.Context, b *Budget) <-chan result {
	return startInLane(ctx, b, LaneLive)
}

func startInLane(ctx context.Context, b *Budget, lane Lane) <-chan result {
	done := make(chan result, 1)
	go func() {
		release, waited, err := b.Acquire(ctx, lane)
		done <- result{release: release, waited: waited, err: err}
	}()
	synctest.Wait()
	return done
}

func (b *Budget) blockedFor() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.cfg.Clock.Now()
	return max(b.blockedUntil.Sub(now), b.quotas[readQuota].blockedUntil.Sub(now), 0)
}

func mustPending(t *testing.T, done <-chan result) {
	t.Helper()
	select {
	case r := <-done:
		t.Fatalf("Acquire returned (err = %v), want it to wait", r.err)
	default:
	}
}

func mustReturn(t *testing.T, done <-chan result) result {
	t.Helper()
	select {
	case r := <-done:
		return r
	default:
		t.Fatal("Acquire waits, want it to return")
		return result{}
	}
}

func mustGrant(t *testing.T, done <-chan result) (release func()) {
	t.Helper()
	r := mustReturn(t, done)
	if r.err != nil {
		t.Fatalf("Acquire: %v", r.err)
	}
	return r.release
}
