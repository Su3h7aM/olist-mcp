package ratelimit

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// fakeClock moves only when a test calls advance. The tests run in synctest
// bubbles, so synctest.Wait tells when each goroutine is parked.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	at time.Time
	c  chan time.Time
}

// newFakeClock starts at the time of the bubble, which context deadlines use.
func newFakeClock() *fakeClock { return &fakeClock{now: time.Now()} }

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) After(d time.Duration) <-chan time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := make(chan time.Time, 1)
	f.timers = append(f.timers, fakeTimer{at: f.now.Add(d), c: c})
	return c
}

// advance moves the clock, fires the timers that are due and waits until all
// goroutines are parked again.
func (f *fakeClock) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	pending := f.timers[:0]
	for _, timer := range f.timers {
		if timer.at.After(f.now) {
			pending = append(pending, timer)
			continue
		}
		timer.c <- f.now
	}
	f.timers = pending
	f.mu.Unlock()
	synctest.Wait()
}

// testConfig gives one token each second, so that expected waits are exact.
func testConfig() Config {
	return Config{PerMinute: 60, Burst: 2, MaxConcurrent: 4, Reserve: 10, MaxBlock: 5 * time.Minute}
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
	return newRegistry(t, cfg).For("empresa_01"), clock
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
	err     error
}

// start calls Acquire in a goroutine and waits until it returns or parks.
func start(ctx context.Context, b *Budget) <-chan result {
	done := make(chan result, 1)
	go func() {
		release, err := b.Acquire(ctx)
		done <- result{release, err}
	}()
	synctest.Wait()
	return done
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
