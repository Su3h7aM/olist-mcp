package retry

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestValidate(t *testing.T) {
	valid := Policy{
		Attempts:  3,
		BaseDelay: time.Second,
		MaxDelay:  time.Minute,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	for name, change := range map[string]func(*Policy){
		"no attempts":        func(p *Policy) { p.Attempts = 0 },
		"no delay":           func(p *Policy) { p.BaseDelay = 0 },
		"maximum below base": func(p *Policy) { p.MaxDelay = time.Millisecond },
	} {
		policy := valid
		change(&policy)
		if err := policy.Validate(); err == nil {
			t.Errorf("%s: Validate accepted the policy", name)
		}
	}
}

func TestBackoff(t *testing.T) {
	policy := Policy{
		Attempts:  10,
		BaseDelay: time.Second,
		MaxDelay:  5 * time.Second,
	}
	lowest := func(time.Duration) time.Duration { return 0 }
	highest := func(d time.Duration) time.Duration { return d - 1 }
	for failures, delay := range []time.Duration{1: 1, 2: 2, 3: 4, 4: 5, 9: 5} {
		if delay == 0 {
			continue
		}
		delay *= time.Second
		if got := policy.Backoff(failures, lowest); got != delay/2 {
			t.Errorf("lowest Backoff(%d) = %s, want %s", failures, got, delay/2)
		}
		if got := policy.Backoff(failures, highest); got != delay-1 {
			t.Errorf("highest Backoff(%d) = %s, want %s", failures, got, delay-1)
		}
		if got := policy.Backoff(failures, nil); got < delay/2 || got >= delay {
			t.Errorf("default Backoff(%d) = %s, want %s to %s", failures, got, delay/2, delay)
		}
	}
	huge := Policy{
		Attempts:  100,
		BaseDelay: time.Hour,
		MaxDelay:  1<<63 - 1,
	}
	if got := huge.Backoff(90, lowest); got <= 0 {
		t.Errorf("Backoff overflows: %s", got)
	}
	tiny := Policy{
		Attempts:  2,
		BaseDelay: 1,
		MaxDelay:  1,
	}
	if got := tiny.Backoff(1, nil); got != 1 {
		t.Errorf("tiny Backoff = %s", got)
	}
}

func TestPause(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		if !Pause(context.Background(), time.Second) || time.Since(start) != time.Second {
			t.Error("Pause did not wait")
		}
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		if Pause(canceled, time.Second) {
			t.Error("Pause ignored the cancellation")
		}
		short, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		start = time.Now()
		if Pause(short, time.Minute) || time.Since(start) != 0 {
			t.Error("Pause waited past the deadline")
		}
	})
}
