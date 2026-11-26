package config

import (
	"testing"
	"time"
)

func TestRefreshDefaults(t *testing.T) {
	got, err := loadRefresh()
	if err != nil || got != defaultRefresh() {
		t.Fatalf("loadRefresh = %+v, %v", got, err)
	}
}

func TestRefreshOverrides(t *testing.T) {
	for name, value := range map[string]string{
		"GATEWAY_REFRESH_ACCESS_MARGIN":   "1m",
		"GATEWAY_REFRESH_DEADLINE_MARGIN": "3h",
		"GATEWAY_REFRESH_INTERVAL":        "30s",
		"GATEWAY_REFRESH_ATTEMPTS":        "5",
		"GATEWAY_REFRESH_BASE_DELAY":      "1s",
		"GATEWAY_REFRESH_MAX_DELAY":       "8s",
	} {
		t.Setenv(name, value)
	}
	want := defaultRefresh()
	want.AccessMargin = time.Minute
	want.DeadlineMargin = 3 * time.Hour
	want.Interval = 30 * time.Second
	want.Retry.Attempts = 5
	want.Retry.BaseDelay = time.Second
	want.Retry.MaxDelay = 8 * time.Second
	if got, err := loadRefresh(); err != nil || got != want {
		t.Fatalf("loadRefresh = %+v, %v", got, err)
	}
}

func TestRefreshRejectsBadValues(t *testing.T) {
	for name, value := range map[string]string{
		"GATEWAY_REFRESH_ACCESS_MARGIN": "-1m",
		"GATEWAY_REFRESH_INTERVAL":      "0s",
		"GATEWAY_REFRESH_ATTEMPTS":      "many",
		"GATEWAY_REFRESH_MAX_DELAY":     "1ms",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			if _, err := loadRefresh(); err == nil {
				t.Errorf("accepted %s", value)
			}
		})
	}
}
