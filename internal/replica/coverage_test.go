package replica

import (
	"testing"
	"time"
)

func TestFreshnessUsesResourceInterval(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	lastSync := now.Add(-4 * time.Minute)
	lag := time.Minute
	for _, test := range []struct {
		interval time.Duration
		current  bool
	}{
		{interval: 0},
		{interval: 2 * time.Minute},
		{interval: 3 * time.Minute, current: true},
	} {
		resource := Resource{Interval: test.interval}
		age, current := resource.Freshness(now, true, &lastSync, &lag)
		if age != 5*time.Minute || current != test.current {
			t.Errorf("interval %s: age=%s, current=%t", test.interval, age, current)
		}
	}
}
