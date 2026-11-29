package sync

import (
	"testing"
	"time"
)

func TestNextListStart(t *testing.T) {
	started := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name     string
		elapsed  time.Duration
		duration *time.Duration
		want     time.Duration
	}{
		{"previous measurement", time.Minute, new(40 * time.Second), 14*time.Minute + 15*time.Second},
		{"no measurement", time.Minute, nil, 14*time.Minute + 55*time.Second},
		{"cycle already ran long", 14*time.Minute + 30*time.Second, new(40 * time.Second), 14*time.Minute + 30*time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := nextListStart(started.Add(tt.elapsed), started, 15*time.Minute, tt.duration); !got.Equal(started.Add(tt.want)) {
				t.Errorf("next start after %s, want %s", got.Sub(started), tt.want)
			}
		})
	}
}

func TestListRetryDelay(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name     string
		next     time.Time
		state    Checkpoint
		attempts int
		duration *time.Duration
		want     time.Duration
	}{
		{name: "first load", want: 5 * time.Second},
		{name: "running list", state: Checkpoint{Stage: StageList, Started: now.Add(-15 * time.Second)}, duration: new(20 * time.Second), want: 5 * time.Second},
		{name: "late list", state: Checkpoint{Stage: StageList, Started: now.Add(-time.Minute)}, duration: new(20 * time.Second), want: time.Second},
		{name: "retry after a failure", next: now.Add(4 * time.Second), state: Checkpoint{Stage: StageList, Started: now.Add(-30 * time.Second)}, attempts: 2, duration: new(20 * time.Second), want: 24 * time.Second},
		{name: "long wait", next: now.Add(15 * time.Minute), duration: new(20 * time.Second), want: time.Minute},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := listRetryDelay(now, tt.next, tt.state, tt.attempts, tt.duration); got != tt.want {
				t.Errorf("retry in %s, want %s", got, tt.want)
			}
		})
	}
}
