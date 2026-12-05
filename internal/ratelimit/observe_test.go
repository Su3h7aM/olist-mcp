package ratelimit

import (
	"math"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

func TestObserveBlocks(t *testing.T) {
	// The clock of a bubble starts at 2000-01-01 00:00:00 UTC.
	const inNinetySeconds = "Sat, 01 Jan 2000 00:01:30 GMT"
	const inThePast = "Fri, 31 Dec 1999 23:59:00 GMT"
	tests := []struct {
		name    string
		status  int
		headers http.Header
		limited bool
		block   time.Duration
	}{
		{"success with no headers", 200, nil, false, 0},
		{"success with 11 left", 200, headers(headerRemaining, "11", headerReset, "30"), false, 0},
		{"success with 10 left", 200, headers(headerRemaining, "10", headerReset, "30"), false, 0},
		{"success with nothing left", 200, headers(headerRemaining, "0", headerReset, "30"), false, 30 * time.Second},
		{"zero with no reset", 200, headers(headerRemaining, "0"), false, 0},
		{"zero with a bad reset", 200, headers(headerRemaining, "0", headerReset, "soon"), false, 0},
		{"bad remaining", 200, headers(headerRemaining, "-1", headerReset, "30"), false, 0},
		{"error with requests left", 403, headers(headerRemaining, "50", headerReset, "30"), false, 0},
		{"error with nothing left", 403, headers(headerRemaining, "0", headerReset, "30"), true, 30 * time.Second},
		{"error with 3 left", 500, headers(headerRemaining, "3", headerReset, "30"), false, 0},
		{"unavailable with Retry-After only", 503, headers(headerRetryAfter, "30"), false, 0},
		{"429 with reset", 429, headers(headerReset, "30"), true, 30 * time.Second},
		{"429 with Retry-After", 429, headers(headerRetryAfter, "5", headerRemaining, "0", headerReset, "30"), true, 5 * time.Second},
		{"429 with Retry-After zero", 429, headers(headerRetryAfter, "0", headerReset, "30"), true, 0},
		{"429 with Retry-After date", 429, headers(headerRetryAfter, inNinetySeconds), true, 90 * time.Second},
		{"429 with Retry-After in the past", 429, headers(headerRetryAfter, inThePast), true, 0},
		{"429 with bad Retry-After", 429, headers(headerRetryAfter, "-5", headerReset, "30"), true, 30 * time.Second},
		{"429 with no headers", 429, nil, true, time.Minute},
		{"429 with negative reset", 429, headers(headerReset, "-30"), true, time.Minute},
		{"429 with huge reset", 429, headers(headerReset, "86400"), true, 5 * time.Minute},
		{"429 with reset above int64 nanoseconds", 429, headers(headerReset, "9223372036854775807"), true, 5 * time.Minute},
		{"429 with reset above uint64", 429, headers(headerReset, "99999999999999999999"), true, 5 * time.Minute},
		{"429 with huge Retry-After", 429, headers(headerRetryAfter, "86400"), true, 5 * time.Minute},
		{"429 with far Retry-After date", 429, headers(headerRetryAfter, "Sun, 02 Jan 2000 00:00:00 GMT"), true, 5 * time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b, _ := newBudget(t, testConfig())
				if got := b.Observe(LaneLive, tc.status, tc.headers); got != tc.limited {
					t.Errorf("limited = %t, want %t", got, tc.limited)
				}
				if got := b.blockedFor(); got != tc.block {
					t.Errorf("block = %s, want %s", got, tc.block)
				}
			})
		})
	}
}

func TestLimitBlockReportsKnownBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, clock := newBudget(t, testConfig())
		b.Observe(LaneSync, 200, headers(headerRemaining, "0", headerReset, "30"))
		if got := b.LimitBlock(LaneSync); got != 30*time.Second {
			t.Errorf("spent read quota: limit block = %s, want 30s", got)
		}
		if got := b.LimitBlock(LaneWrite); got != 0 {
			t.Errorf("spent read quota: write limit block = %s, want none", got)
		}
		b.Observe(LaneLive, 429, headers(headerRetryAfter, "90"))
		clock.advance(30 * time.Second)
		for _, lane := range []Lane{LaneSync, LaneWrite} {
			if got := b.LimitBlock(lane); got != time.Minute {
				t.Errorf("lane %d: limit block = %s, want %s", lane, got, time.Minute)
			}
		}
		clock.advance(2 * time.Minute)
		if got := b.LimitBlock(LaneSync); got != 0 {
			t.Errorf("ended block: limit block = %s, want none", got)
		}
	})
}

func TestDefaultBlockRespectsMaximum(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		cfg.MaxBlock = 10 * time.Second
		b, _ := newBudget(t, cfg)
		b.Observe(LaneLive, 429, nil)
		if got := b.blockedFor(); got != cfg.MaxBlock {
			t.Errorf("block = %s, want %s", got, cfg.MaxBlock)
		}
	})
}

func TestObserveNeverShortensBlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, clock := newBudget(t, testConfig())
		b.Observe(LaneLive, 429, headers(headerReset, "60"))
		clock.advance(10 * time.Second)

		// Late responses of requests that started before the block.
		b.Observe(LaneLive, 429, headers(headerRetryAfter, "1"))
		b.Observe(LaneLive, 200, headers(headerRemaining, "100", headerReset, "1"))

		if got, want := b.blockedFor(), 50*time.Second; got != want {
			t.Errorf("block = %s, want %s", got, want)
		}
	})
}

func TestObserveAdaptsRate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newBudget(t, testConfig())
		// The steps run in order on one budget.
		for _, step := range []struct {
			limit string
			want  float64
		}{
			{"40", 40},
			{"bad", 40},
			{"0", 40},
			{"-5", 40},
			{"", 40},
			{"10", 10},
			{"3", 3},
			{"70", 70},
			{"100000", 100000},
			{"99999999999999999999", math.MaxUint64},
		} {
			b.Observe(LaneLive, 200, headers(headerLimit, step.limit))
			if got, want := b.quotas[readQuota].limiter.Limit(), perMinute(step.want); got != want {
				t.Errorf("after limit %q: rate = %v, want %v", step.limit, got, want)
			}
		}
	})
}

func TestObserveKeepsRateOnLimitResponse(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				budget, clock := newBudget(t, testConfig())
				budget.Observe(LaneLive, http.StatusOK, headers(headerLimit, "40"))
				if !budget.Observe(LaneLive, status, headers(headerLimit, "4", headerRemaining, "0", headerReset, "1")) {
					t.Fatal("Observe did not report a limit response")
				}
				if got := budget.blockedFor(); got != time.Second {
					t.Errorf("block = %s, want 1s", got)
				}
				if got, want := budget.quotas[readQuota].limiter.Limit(), perMinute(40); got != want {
					t.Errorf("rate after limit response = %v, want %v", got, want)
				}
				clock.advance(time.Second)
				budget.Observe(LaneLive, http.StatusOK, headers(headerLimit, "60"))
				if got, want := budget.quotas[readQuota].limiter.Limit(), perMinute(60); got != want {
					t.Errorf("rate after success = %v, want %v", got, want)
				}
			})
		})
	}
}

func TestLowerRateMakesCallersWaitLonger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cfg := testConfig()
		b, clock := newBudget(t, cfg)
		for range cfg.Burst {
			mustGrant(t, start(t.Context(), b))()
		}
		b.Observe(LaneLive, 200, headers(headerLimit, "30")) // one request every two seconds

		done := start(t.Context(), b)
		clock.advance(time.Second)
		mustPending(t, done)
		clock.advance(time.Second)
		mustGrant(t, done)
	})
}

func TestEffectiveRate(t *testing.T) {
	cfg := testConfig()
	b := newRegistry(t, cfg).For("account")
	assertRates := func(read, write float64) {
		t.Helper()
		if r, w := b.quotas[readQuota].effectiveRate(b.percent), b.quotas[writeQuota].effectiveRate(b.percent); r != read || w != write {
			t.Fatalf("rates = %g read and %g write, want %g and %g", r, w, read, write)
		}
	}
	setShare := func(percent int) {
		t.Helper()
		var schedule *accounts.Schedule
		if percent > 0 {
			schedule = oneShare(percent)
		}
		if err := b.SetSchedule(schedule); err != nil {
			t.Fatal(err)
		}
	}
	assertRates(15, 15)
	setShare(1)
	assertRates(0.3, 0.3)
	b.Observe(LaneLive, http.StatusOK, headers(headerLimit, "120"))
	b.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "80"))
	setShare(0)
	assertRates(60, 40)
	setShare(25)
	assertRates(30, 20)
	b.Observe(LaneWrite, http.StatusOK, headers(headerLimit, "140"))
	assertRates(30, 35)
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		value string
		wait  time.Duration
		ok    bool
	}{
		"missing":      {"", 0, false},
		"malformed":    {"soon", 0, false},
		"negative":     {"-5", 0, false},
		"seconds":      {"90", 90 * time.Second, true},
		"huge seconds": {"99999999999999999999", math.MaxInt64, true},
		"date":         {"Thu, 01 Jan 2026 12:00:30 GMT", 30 * time.Second, true},
		"past date":    {"Thu, 01 Jan 2026 11:00:00 GMT", 0, true},
	} {
		wait, ok := RetryAfter(headers(headerRetryAfter, tc.value), now)
		if wait != tc.wait || ok != tc.ok {
			t.Errorf("%s: RetryAfter(%q) = %s, %t, want %s, %t", name, tc.value, wait, ok, tc.wait, tc.ok)
		}
	}
}
