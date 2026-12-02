package config

import (
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

func TestProxyDefaultsAreValid(t *testing.T) {
	p, err := loadProxy()
	if err != nil || p != defaultProxy() {
		t.Fatalf("loadProxy = %+v, %v", p, err)
	}
	if _, err := ratelimit.NewRegistry(p.Budget); err != nil {
		t.Error(err)
	}
	if p.UpstreamTimeout >= p.RequestTimeout {
		t.Errorf("one attempt can use the whole request time: %+v", p)
	}
}

func TestProxyOverrides(t *testing.T) {
	for name, value := range map[string]string{
		defaultPercentEnv:                     "70",
		"GATEWAY_BUDGET_BURST":                "4",
		"GATEWAY_BUDGET_MAX_CONCURRENT":       "4",
		"GATEWAY_BUDGET_MAX_BLOCK":            "3m",
		"GATEWAY_RETRY_ATTEMPTS":              "6",
		"GATEWAY_RETRY_BASE_DELAY":            "1s",
		"GATEWAY_RETRY_MAX_DELAY":             "7s",
		"GATEWAY_REQUEST_TIMEOUT":             "90s",
		"GATEWAY_UPSTREAM_TIMEOUT":            "8s",
		"GATEWAY_UPSTREAM_MAX_RESPONSE_BYTES": "1024",
	} {
		t.Setenv(name, value)
	}
	var want Proxy
	want.Budget = ratelimit.Config{DefaultPercent: 70, Burst: 4, MaxConcurrent: 4, MaxBlock: 3 * time.Minute}
	want.Retry.Attempts, want.Retry.BaseDelay, want.Retry.MaxDelay = 6, time.Second, 7*time.Second
	want.RequestTimeout, want.UpstreamTimeout, want.MaxResponseBytes = 90*time.Second, 8*time.Second, 1024
	if p, err := loadProxy(); err != nil || p != want {
		t.Errorf("loadProxy = %+v, %v, want %+v", p, err, want)
	}
}

func TestProxyRejectsCapacityOutsideClientReserveAndOlistShortLimit(t *testing.T) {
	for _, name := range []string{"GATEWAY_BUDGET_BURST", "GATEWAY_BUDGET_MAX_CONCURRENT"} {
		t.Run(name, func(t *testing.T) {
			for _, value := range []string{"1", "5"} {
				t.Setenv(name, value)
				_, err := loadProxy()
				if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "between 2 and 4") {
					t.Errorf("loadProxy error = %v, want a capacity error for %s=%s", err, name, value)
				}
			}
		})
	}
}

func TestProxyRejectsMalformedValues(t *testing.T) {
	t.Setenv("GATEWAY_BUDGET_BURST", "many")
	t.Setenv("GATEWAY_REQUEST_TIMEOUT", "60")
	_, err := loadProxy()
	if err == nil {
		t.Fatal("loadProxy accepted malformed values")
	}
	for _, name := range []string{"GATEWAY_BUDGET_BURST", "GATEWAY_REQUEST_TIMEOUT"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

func TestProxyRejectsInvalidDefaultBudgetShare(t *testing.T) {
	for _, value := range []string{"0", "101", "1.5"} {
		t.Setenv(defaultPercentEnv, value)
		_, err := loadProxy()
		if err == nil || !strings.Contains(err.Error(), defaultPercentEnv) || !strings.Contains(err.Error(), "between 1 and 100") {
			t.Errorf("loadProxy error for %s=%s = %v", defaultPercentEnv, value, err)
		}
	}
}

func TestReportBudgetShowsTheOneDefaultShare(t *testing.T) {
	t.Setenv(defaultPercentEnv, "65")
	var out strings.Builder
	if err := ReportBudget(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), "GATEWAY_BUDGET_DEFAULT_PERCENT=65\n") || strings.Contains(out.String(), "READ") || strings.Contains(out.String(), "WRITE") {
		t.Fatalf("budget report = %q", out.String())
	}
}

func TestLoadRejectsRemovedBudgetSettings(t *testing.T) {
	for _, name := range []string{
		"GATEWAY_BUDGET_PER_MINUTE", "GATEWAY_BUDGET_WRITE_PER_MINUTE", "GATEWAY_BUDGET_RESERVE",
		"GATEWAY_BUDGET_DEFAULT_READ_PERCENT", "GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GATEWAY_DATABASE_URL", "postgres://localhost/test")
			for _, value := range []string{"30", ""} {
				t.Setenv(name, value)
				_, err := Load()
				if err == nil || !strings.Contains(err.Error(), name+" was removed") || !strings.Contains(err.Error(), defaultPercentEnv) {
					t.Errorf("Load error for %s=%q = %v", name, value, err)
				}
			}
		})
	}
}
