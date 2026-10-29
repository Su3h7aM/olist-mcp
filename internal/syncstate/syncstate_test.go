package syncstate

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newTestRegistry() (*Registry, *fakeClock, *bytes.Buffer) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	clock := &fakeClock{t: time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)}
	return New(log, clock.now), clock, &buf
}

func TestPassLifecycle(t *testing.T) {
	r, clock, buf := newTestRegistry()
	r.CycleStarted("a", []string{"produtos", "contatos"})
	snap := r.Snapshot("a")
	if len(snap.Resources) != 2 || snap.Resources[0].Phase != PhaseQueued || !snap.NextRun.IsZero() {
		t.Fatalf("after cycle start: %+v", snap)
	}

	r.PassStarted("a", "produtos", KindFull, time.Time{})
	clock.advance(20 * time.Second)
	r.PassProgress("a", "produtos", Progress{Pages: 1, Records: 40, Total: 400})
	snap = r.Snapshot("a")
	if got := snap.Resources[0]; got.Phase != PhaseRunning || got.Progress.Records != 40 || got.Progress.Total != 400 {
		t.Fatalf("running: %+v", got)
	}

	clock.advance(time.Minute)
	r.PassFinished("a", "produtos", Progress{Pages: 4, Records: 400, Total: 400}, nil)
	got := r.Snapshot("a").Resources[0]
	if got.Phase != PhaseIdle || got.LastDuration != 80*time.Second || got.LastError != "" {
		t.Fatalf("finished: %+v", got)
	}

	r.PassStarted("a", "contatos", KindDelta, clock.now().Add(-time.Hour))
	r.PassFinished("a", "contatos", Progress{}, errors.New("olist API returned HTTP 401"))
	got = r.Snapshot("a").Resources[1]
	if got.Phase != PhaseFailed || got.LastError != "olist API returned HTTP 401" {
		t.Fatalf("failed: %+v", got)
	}

	next := clock.now().Add(15 * time.Minute)
	r.CycleFinished("a")
	r.SetNextRun("a", next)
	snap = r.Snapshot("a")
	if snap.Cycle != 1 || !snap.NextRun.Equal(next) {
		t.Fatalf("cycle end: %+v", snap)
	}
	for _, want := range []string{"sync cycle started", "sync pass started", "sync pass progress", "sync pass complete", "sync pass failed", "sync cycle finished", "HTTP 401"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, buf.String())
		}
	}
}

// Progress is logged at most every 15 seconds so a backfill cannot flood the terminal.
func TestProgressLogIsThrottled(t *testing.T) {
	r, clock, buf := newTestRegistry()
	r.PassStarted("a", "produtos", KindFull, time.Time{})
	for i := 1; i <= 50; i++ {
		clock.advance(time.Second)
		r.PassProgress("a", "produtos", Progress{Records: i})
	}
	if n := strings.Count(buf.String(), "sync pass progress"); n < 2 || n > 4 {
		t.Fatalf("%d progress lines over 50s, want about 3:\n%s", n, buf.String())
	}
	if r.Snapshot("a").Resources[0].Progress.Records != 50 {
		t.Fatal("state must track every update even when the log does not")
	}
}

func TestDemandCountsAndLevels(t *testing.T) {
	r, _, buf := newTestRegistry()
	r.Demand("a", DemandMirrorHit, "pedidos", "", time.Millisecond)
	r.Demand("a", DemandLiveFetch, "pedidos", "", 120*time.Millisecond)
	r.Demand("a", DemandLiveSearch, "pedidos", "", 300*time.Millisecond)
	r.Demand("a", DemandRateLimit, "pedidos", "retry in 12s", 0)
	r.Demand("a", DemandError, "contatos", "account requires reauthorization", 0)
	d := r.Snapshot("a").Demand
	if d.MirrorHits != 1 || d.LiveFetches != 1 || d.LiveSearches != 1 || d.RateLimited != 1 || d.Errors != 1 {
		t.Fatalf("%+v", d)
	}
	if d.LastError != "account requires reauthorization" {
		t.Fatalf("last error = %q", d.LastError)
	}
	if !strings.Contains(buf.String(), "level=WARN") || !strings.Contains(buf.String(), "level=DEBUG") {
		t.Fatalf("expected warn for failures and debug for mirror hits:\n%s", buf.String())
	}
}

func TestCacheStateAndUnknownAccount(t *testing.T) {
	r, _, buf := newTestRegistry()
	r.CacheState("a", 3, 10, 1)
	if c := r.Snapshot("a").Cache; c.Queued != 3 || c.Written != 10 || c.Dropped != 1 {
		t.Fatalf("%+v", c)
	}
	if strings.Contains(buf.String(), "cache") {
		t.Fatal("CacheState must not log")
	}
	if s := r.Snapshot("nobody"); s.ID != "nobody" || len(s.Resources) != 0 {
		t.Fatalf("%+v", s)
	}
}

// A snapshot is a copy: later updates must not change one already taken.
func TestSnapshotIsACopy(t *testing.T) {
	r, _, _ := newTestRegistry()
	r.PassStarted("a", "produtos", KindFull, time.Time{})
	snap := r.Snapshot("a")
	r.PassProgress("a", "produtos", Progress{Records: 99})
	if snap.Resources[0].Progress.Records != 0 {
		t.Fatal("snapshot changed after the fact")
	}
}

func TestConcurrentUse(t *testing.T) {
	r, _, _ := newTestRegistry()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				r.PassStarted("a", "produtos", KindFull, time.Time{})
				r.PassProgress("a", "produtos", Progress{Records: j})
				r.Demand("a", DemandLiveFetch, "pedidos", "", 0)
				r.CacheState("a", j, uint64(j), 0)
				_ = r.Snapshot("a")
			}
		}()
	}
	wg.Wait()
}
