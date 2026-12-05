package sync

import (
	"testing"
	"time"
)

func TestNextListStart(t *testing.T) {
	started := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		name    string
		elapsed time.Duration
		want    time.Duration
	}{
		{"fast list", time.Minute, 13*time.Minute + 55*time.Second},
		{"slow list keeps half the interval", 13 * time.Minute, 20*time.Minute + 30*time.Second},
		{"list overran its interval", 20 * time.Minute, 27*time.Minute + 30*time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := nextListStart(started.Add(tt.elapsed), started, 15*time.Minute, tt.elapsed); !got.Equal(started.Add(tt.want)) {
				t.Errorf("next start after %s, want %s", got.Sub(started), tt.want)
			}
		})
	}
}
