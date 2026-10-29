package ratelimit

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// fakeClock moves time forward only when Wait sleeps, so tests never
// wait out a real window. Its times are UTC; the limiter reads the period
// from America/Sao_Paulo, which is UTC-3 on the dates below.
type fakeClock struct {
	mu    sync.Mutex
	t     time.Time
	waits []time.Duration
}

// newFakeClock starts at 12:00 UTC, 09:00 in Sao Paulo: the day period.
func newFakeClock() *fakeClock {
	return newFakeClockAt(time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC))
}

func newFakeClockAt(t time.Time) *fakeClock {
	return &fakeClock{t: t}
}

// newFakeClockSP starts at a wall time in America/Sao_Paulo, so period
// boundaries can be named in the zone the schedule uses.
func newFakeClockSP(t *testing.T, hour, min, sec int) *fakeClock {
	t.Helper()
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Fatalf("load schedule zone: %v", err)
	}
	return newFakeClockAt(time.Date(2026, 10, 29, hour, min, sec, 0, loc))
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) wait(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits = append(c.waits, d)
	c.t = c.t.Add(d)
	return nil
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *fakeClock) waited() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waits...)
}

func mustLimiter(t *testing.T, fallback, day, night int, c clock, opts ...Option) *Limiter {
	t.Helper()
	l, err := newLimiter(fallback, day, night, c, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNewDefaultsAndValidates(t *testing.T) {
	l, err := New(0, 0, 0)
	if err != nil {
		t.Fatalf("New(0, 0, 0): %v", err)
	}
	if got := l.Limit(); got != DefaultFallback {
		t.Fatalf("fallback = %d, want %d", got, DefaultFallback)
	}
	for _, tc := range []struct{ fallback, day, night int }{
		{-1, 50, 80},
		{60, 9, 80},
		{60, 61, 80},
		{60, 50, 9},
		{60, 50, 91},
		{0, 0, 5},
	} {
		if _, err := New(tc.fallback, tc.day, tc.night); err == nil {
			t.Errorf("New(%d, %d, %d) accepted invalid parameters", tc.fallback, tc.day, tc.night)
		}
	}
	for _, tc := range []struct{ fallback, day, night int }{
		{60, 10, 10},
		{60, 60, 90},
		{1, 50, 80},
		{140, 50, 80},
	} {
		if _, err := New(tc.fallback, tc.day, tc.night); err != nil {
			t.Errorf("New(%d, %d, %d): %v", tc.fallback, tc.day, tc.night, err)
		}
	}
}

func TestDayCeilingRespected(t *testing.T) {
	clock := newFakeClock() // 09:00 in Sao Paulo: day, ceiling 60% of 10 = 6.
	l := mustLimiter(t, 10, 50, 80, clock)
	ctx := context.Background()

	for i := 0; i < 6; i++ {
		if err := l.Wait(ctx, true); err != nil {
			t.Fatalf("on-demand read %d: %v", i, err)
		}
	}
	if got := len(clock.waited()); got != 0 {
		t.Fatalf("spaced or waited %d times within the ceiling", got)
	}
	err := l.Wait(ctx, true)
	denied, ok := err.(*DeniedError)
	if !ok {
		t.Fatalf("seventh read err = %v, want *DeniedError", err)
	}
	if denied.RetryAfter != time.Minute {
		t.Fatalf("retry after = %v, want 1m until the window resets", denied.RetryAfter)
	}
}

func TestNightCeilingHigher(t *testing.T) {
	clock := newFakeClockAt(time.Date(2026, 10, 29, 22, 0, 0, 0, time.UTC)) // 19:00 in Sao Paulo.
	l := mustLimiter(t, 10, 50, 80, clock)
	ctx := context.Background()

	// Night ceiling 90% of 10 = 9.
	for i := 0; i < 9; i++ {
		if err := l.Wait(ctx, true); err != nil {
			t.Fatalf("on-demand read %d: %v", i, err)
		}
	}
	if err := l.Wait(ctx, true); err == nil {
		t.Fatal("tenth read allowed above the night ceiling of 9")
	}
}

func TestDayNightBoundaries(t *testing.T) {
	ctx := context.Background()

	// 05:59:59 in Sao Paulo is night (ceiling 9 of 10); 06:00:00 is day
	// (ceiling 6).
	dawnClock := newFakeClockSP(t, 5, 59, 59)
	dawn := mustLimiter(t, 10, 50, 80, dawnClock)
	for i := 0; i < 7; i++ {
		if err := dawn.Wait(ctx, true); err != nil {
			t.Fatalf("night read %d: %v", i, err)
		}
	}
	dawnClock.advance(time.Second) // 06:00:00, day.
	if err := dawn.Wait(ctx, true); err == nil {
		t.Fatal("eighth read allowed after the 06:00 switch to the day ceiling of 6")
	} else if _, ok := err.(*DeniedError); !ok {
		t.Fatalf("eighth read err = %v, want *DeniedError", err)
	}

	// 17:59 in Sao Paulo is day; 18:00 is night.
	duskClock := newFakeClockSP(t, 17, 59, 0)
	dusk := mustLimiter(t, 10, 50, 80, duskClock)
	for i := 0; i < 6; i++ {
		if err := dusk.Wait(ctx, true); err != nil {
			t.Fatalf("day read %d: %v", i, err)
		}
	}
	if err := dusk.Wait(ctx, true); err == nil {
		t.Fatal("seventh read allowed under the day ceiling of 6")
	}
	duskClock.advance(time.Minute) // 18:00, night.
	if err := dusk.Wait(ctx, true); err != nil {
		t.Fatalf("read after the 18:00 switch to the night ceiling: %v", err)
	}
}

func TestBackgroundTargetWithAgentActive(t *testing.T) {
	clock := newFakeClock() // Day: ceiling 6, target 5.
	l := mustLimiter(t, 10, 50, 80, clock)
	ctx := context.Background()

	if err := l.Wait(ctx, true); err != nil {
		t.Fatalf("on-demand read: %v", err)
	}
	// The on-demand read counts, so four background reads fill the target of
	// 5, paced 12 seconds apart across the minute.
	for index := 0; index < 4; index++ {
		if err := l.Wait(ctx, false); err != nil {
			t.Fatalf("background read %d: %v", index, err)
		}
	}
	if got, want := clock.waited(), []time.Duration{12 * time.Second, 12 * time.Second, 12 * time.Second}; !equalDurations(got, want) {
		t.Fatalf("pacing waits = %v, want %v", got, want)
	}
	// The fifth background read exceeds the target, so it waits for the
	// window to reset even though the ceiling has room.
	start := clock.now()
	if err := l.Wait(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got := clock.now().Sub(start); got != 24*time.Second {
		t.Fatalf("background read waited %v, want 24s to the window reset", got)
	}

	// A new window does not lift the cap: background work still fills only
	// the target of 5, and the sixth read waits for the next reset.
	clock.advance(60 * time.Second)
	fresh := clock.now()
	for index := 0; index < 5; index++ {
		if err := l.Wait(ctx, false); err != nil {
			t.Fatalf("background read %d in new window: %v", index, err)
		}
	}
	if elapsed := clock.now().Sub(fresh); elapsed >= time.Minute {
		t.Fatalf("five background reads took %v, want under 1m", elapsed)
	}
	if err := l.Wait(ctx, false); err != nil {
		t.Fatalf("sixth background read in new window: %v", err)
	}
	if got := clock.now().Sub(fresh); got != time.Minute {
		t.Fatalf("sixth background read at +%v, want +1m: background exceeded day target 5", got)
	}
}

func TestBackgroundUsesTargetWhenAgentIdle(t *testing.T) {
	clock := newFakeClock() // Day, no agent: background may use only the target of 5.
	start := clock.now()
	l := mustLimiter(t, 10, 50, 80, clock)
	ctx := context.Background()

	for index := 0; index < 5; index++ {
		if err := l.Wait(ctx, false); err != nil {
			t.Fatalf("background read %d: %v", index, err)
		}
	}
	if got, want := clock.waited(), []time.Duration{12 * time.Second, 12 * time.Second, 12 * time.Second, 12 * time.Second}; !equalDurations(got, want) {
		t.Fatalf("pacing waits = %v, want %v", got, want)
	}
	// The sixth read must wait for the window to reset, then proceeds.
	if err := l.Wait(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got := clock.now().Sub(start); got != time.Minute {
		t.Fatalf("sixth read at +%v, want +1m", got)
	}
}

func TestExternalConsumptionReducesCapacity(t *testing.T) {
	clock := newFakeClock() // Day: ceiling 6, but others spent 6 of the 10.
	l := mustLimiter(t, 10, 50, 80, clock)
	ctx := context.Background()

	l.Observe(10, 4, 60, clock.now())
	if err := l.Wait(ctx, true); err == nil {
		t.Fatal("on-demand read allowed although others spent the window")
	} else {
		denied, ok := err.(*DeniedError)
		if !ok {
			t.Fatalf("on-demand err = %v, want *DeniedError", err)
		}
		if denied.RetryAfter != time.Minute {
			t.Fatalf("retry after = %v, want 1m", denied.RetryAfter)
		}
	}
	if got := len(clock.waited()); got != 0 {
		t.Fatalf("on-demand read waited %d times", got)
	}
	// A background read waits until the window resets.
	if err := l.Wait(ctx, false); err != nil {
		t.Fatalf("background Wait returned %v, want a window wait", err)
	}
	if got, want := clock.waited(), []time.Duration{60 * time.Second}; !equalDurations(got, want) {
		t.Fatalf("background waits = %v, want %v", got, want)
	}

	// The reset restores capacity: the window ended, so only our own (zero)
	// calls count.
	clock.advance(time.Minute)
	if err := l.Wait(ctx, true); err != nil {
		t.Fatalf("on-demand after reset: %v", err)
	}
}

func TestObservationsDoNotDoubleCountOurReads(t *testing.T) {
	clock := newFakeClock() // Day ceiling 6.
	// Others used 2, we used 2 more, and the next report saw our two:
	// used is 4, not 6.
	l := mustLimiter(t, 10, 50, 80, clock)
	ctx := context.Background()

	l.Observe(10, 8, 60, clock.now())
	for i := 0; i < 2; i++ {
		if err := l.Wait(ctx, true); err != nil {
			t.Fatal(err)
		}
	}
	clock.advance(10 * time.Second)
	l.Observe(10, 6, 50, clock.now())
	for i := 0; i < 2; i++ {
		if err := l.Wait(ctx, true); err != nil {
			t.Fatalf("read after fresh observation %d: %v", i, err)
		}
	}
	if err := l.Wait(ctx, true); err == nil {
		t.Fatal("read allowed above used 6 of ceiling 6")
	}
}

func TestBackgroundSpacingMinimumOneSecond(t *testing.T) {
	// Night target 80 of 100 paces below a second, but the burst cap floors
	// background reads at one second apart.
	clock := newFakeClockAt(time.Date(2026, 10, 29, 22, 0, 0, 0, time.UTC))
	l := mustLimiter(t, 100, 50, 80, clock)
	ctx := context.Background()

	if err := l.Wait(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := l.Wait(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got, want := clock.waited(), []time.Duration{time.Second}; !equalDurations(got, want) {
		t.Fatalf("waits = %v, want %v", got, want)
	}
	// On-demand reads are never spaced.
	if err := l.Wait(ctx, true); err != nil {
		t.Fatal(err)
	}
	if err := l.Wait(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := len(clock.waited()); got != 1 {
		t.Fatalf("on-demand reads waited: %v", clock.waited())
	}
}

func TestRateLimited429BlocksBackground(t *testing.T) {
	clock := newFakeClock() // Day target 30 and ceiling 36 of 60.
	l := mustLimiter(t, 60, 50, 80, clock)
	ctx := context.Background()

	l.NoteRateLimited(30 * time.Second)
	if err := l.Wait(ctx, true); err == nil {
		t.Fatal("on-demand read allowed through a 429 block")
	} else {
		denied, ok := err.(*DeniedError)
		if !ok {
			t.Fatalf("on-demand err = %v, want *DeniedError", err)
		}
		if denied.RetryAfter != 30*time.Second {
			t.Fatalf("retry after = %v, want 30s", denied.RetryAfter)
		}
	}
	if got := len(clock.waited()); got != 0 {
		t.Fatalf("on-demand read waited: %v", clock.waited())
	}

	// A background read waits out the block, then proceeds.
	if err := l.Wait(ctx, false); err != nil {
		t.Fatal(err)
	}
	if got, want := clock.waited(), []time.Duration{30 * time.Second}; !equalDurations(got, want) {
		t.Fatalf("waits = %v, want %v", got, want)
	}
}

func TestRateLimited429WaitsAtLeastOneSecond(t *testing.T) {
	clock := newFakeClock()
	l := mustLimiter(t, 60, 50, 80, clock)

	l.NoteRateLimited(0)
	if err := l.Wait(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got, want := clock.waited(), []time.Duration{time.Second}; !equalDurations(got, want) {
		t.Fatalf("waits = %v, want %v", got, want)
	}
}

func TestOnLimitLearnedFiresOnAppearAndChange(t *testing.T) {
	clock := newFakeClock()
	var learned []int
	l := mustLimiter(t, 60, 50, 80, clock, WithOnLimitLearned(func(limit int) { learned = append(learned, limit) }))
	at := clock.now()

	l.Observe(60, 59, 60, at)
	l.Observe(60, 58, 59, at)
	l.Observe(0, 0, 0, at) // invalid: ignored
	l.Observe(30, 29, 60, at)
	if len(learned) != 2 || learned[0] != 60 || learned[1] != 30 {
		t.Fatalf("learned = %v, want [60 30]", learned)
	}
	if got := l.Limit(); got != 30 {
		t.Fatalf("Limit = %d, want most recent 30", got)
	}
}

func TestCancelledContextConsumesNoBudget(t *testing.T) {
	clock := newFakeClock()
	l := mustLimiter(t, 10, 50, 80, clock)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.Wait(ctx, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait with cancelled ctx = %v, want context.Canceled", err)
	}
	if err := l.Wait(ctx, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("background Wait with cancelled ctx = %v, want context.Canceled", err)
	}
	if err := l.Wait(context.Background(), true); err != nil {
		t.Fatal(err)
	}
}

func TestCancelDuringWaitReturnsPromptly(t *testing.T) {
	// Real clock: with a day ceiling of 1 the second background read must
	// wait out the window, so cancellation has to end it long before that.
	l, err := New(1, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Wait(context.Background(), false); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	began := time.Now()
	err = l.Wait(ctx, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(began); elapsed > 5*time.Second {
		t.Fatalf("cancelled wait took %v", elapsed)
	}
}

func TestConcurrentOnDemandWaitsRespectCeiling(t *testing.T) {
	clock := newFakeClock() // Day ceiling 120 of 200.
	l := mustLimiter(t, 200, 50, 80, clock)

	const workers = 120
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- l.Wait(context.Background(), true)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := len(clock.waited()); got != 0 {
		t.Fatalf("on-demand reads waited: %v", clock.waited())
	}
	if err := l.Wait(context.Background(), true); err == nil {
		t.Fatal("read allowed above the day ceiling of 120")
	}
}

func equalDurations(got, want []time.Duration) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// TestBackgroundNeverExceedsTargetWhenAgentIdle locks the background share
// to the day target when no agent is active.
func TestBackgroundNeverExceedsTargetWhenAgentIdle(t *testing.T) {
	clk := newFakeClockSP(t, 9, 0, 0) // Day: target 50% of 10 = 5.
	limiter := mustLimiter(t, 10, 50, 80, clk)
	ctx := context.Background()
	start := clk.now()
	for index := 0; index < 5; index++ {
		if err := limiter.Wait(ctx, false); err != nil {
			t.Fatalf("background read %d: %v", index, err)
		}
	}
	if elapsed := clk.now().Sub(start); elapsed >= time.Minute {
		t.Fatalf("five background reads took %v, want under 1m", elapsed)
	}
	if err := limiter.Wait(ctx, false); err != nil {
		t.Fatalf("sixth background read: %v", err)
	}
	if got := clk.now().Sub(start); got != time.Minute {
		t.Fatalf("sixth background read at +%v, want +1m: background exceeded day target 5", got)
	}
}

func TestBackgroundTargetAtNight(t *testing.T) {
	clk := newFakeClockSP(t, 19, 0, 0) // Night: target 80% of 10 = 8.
	limiter := mustLimiter(t, 10, 50, 80, clk)
	ctx := context.Background()
	start := clk.now()
	for index := 0; index < 8; index++ {
		if err := limiter.Wait(ctx, false); err != nil {
			t.Fatalf("background read %d: %v", index, err)
		}
	}
	if elapsed := clk.now().Sub(start); elapsed >= time.Minute {
		t.Fatalf("eight background reads took %v, want under 1m", elapsed)
	}
	if err := limiter.Wait(ctx, false); err != nil {
		t.Fatalf("ninth background read: %v", err)
	}
	if got := clk.now().Sub(start); got != time.Minute {
		t.Fatalf("ninth background read at +%v, want +1m: background exceeded night target 8", got)
	}
}
