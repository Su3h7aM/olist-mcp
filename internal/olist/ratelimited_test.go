package olist

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type countingLimiter struct{ waits atomic.Int32 }

func (l *countingLimiter) Wait(context.Context, bool) error { l.waits.Add(1); return nil }

func newThrottledReader(t *testing.T, handler http.HandlerFunc) (*LimitedReader, *countingLimiter, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
	if err != nil {
		t.Fatal(err)
	}
	limiter := &countingLimiter{}
	reader, err := NewLimitedReader(client, limiter, false)
	if err != nil {
		t.Fatal(err)
	}
	var slept []time.Duration
	reader.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	return reader, limiter, &slept
}

// TestReaderWaitsOutARateLimit: a 429 is retried after the wait Olist names,
// and every attempt spends the local budget.
func TestReaderWaitsOutARateLimit(t *testing.T) {
	var calls atomic.Int32
	reader, limiter, slept := newThrottledReader(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("X-RateLimit-Reset", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	})
	raw, err := reader.Get(context.Background(), "/produtos", nil)
	if err != nil || string(raw) != `{"ok":true}` {
		t.Fatalf("%s %v", raw, err)
	}
	if len(*slept) != 1 || (*slept)[0] != 7*time.Second {
		t.Fatalf("slept %v, want one 7s wait", *slept)
	}
	if limiter.waits.Load() != 2 {
		t.Fatalf("budget spent %d times, want 2", limiter.waits.Load())
	}
}

// TestReaderGivesUpOnPersistentRateLimit: it must not loop forever.
func TestReaderGivesUpOnPersistentRateLimit(t *testing.T) {
	var calls atomic.Int32
	reader, _, slept := newThrottledReader(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	_, err := reader.Get(context.Background(), "/produtos", nil)
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("err = %v, want the 429", err)
	}
	if calls.Load() != maxRateLimitRetries+1 || len(*slept) != maxRateLimitRetries {
		t.Fatalf("calls %d, sleeps %d", calls.Load(), len(*slept))
	}
}

// TestReaderDoesNotRetryOtherErrors: only 429 is waited out.
func TestReaderDoesNotRetryOtherErrors(t *testing.T) {
	var calls atomic.Int32
	reader, _, slept := newThrottledReader(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	})
	if _, err := reader.Get(context.Background(), "/produtos", nil); err == nil {
		t.Fatal("expected an error")
	}
	if calls.Load() != 1 || len(*slept) != 0 {
		t.Fatalf("calls %d, sleeps %v", calls.Load(), *slept)
	}
}

func TestRateLimitPause(t *testing.T) {
	for _, tc := range []struct {
		he   HTTPError
		want time.Duration
	}{
		{HTTPError{RetryAfter: "15"}, 15 * time.Second},
		{HTTPError{RateLimitReset: "5"}, 5 * time.Second},
		{HTTPError{RetryAfter: "3", RateLimitReset: "9"}, 3 * time.Second},
		{HTTPError{RetryAfter: "soon", RateLimitReset: "9"}, 9 * time.Second},
		{HTTPError{RetryAfter: "0"}, defaultRateLimitPause},
		{HTTPError{RetryAfter: "-4"}, defaultRateLimitPause},
		{HTTPError{}, defaultRateLimitPause},
		{HTTPError{RetryAfter: "99999"}, maxRateLimitPause},
	} {
		if got := rateLimitPause(&tc.he); got != tc.want {
			t.Errorf("%+v = %v, want %v", tc.he, got, tc.want)
		}
	}
}

// TestOnDemandReaderNeverSleepsOutARateLimit: an agent is waiting, so a 429 is
// returned at once with the wait Olist asked for.
func TestOnDemandReaderNeverSleepsOutARateLimit(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("X-RateLimit-Reset", "17")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	client, _ := NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
	reader, _ := NewLimitedReader(client, &countingLimiter{}, true)
	reader.sleep = func(context.Context, time.Duration) error { t.Error("an on-demand read slept"); return nil }
	_, err := reader.Get(context.Background(), "/pedidos", nil)
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
	wait, ok := RetryAfter(err)
	if !ok || wait != 17*time.Second {
		t.Fatalf("RetryAfter = %v, %v", wait, ok)
	}
	if _, ok := RetryAfter(errors.New("boom")); ok {
		t.Fatal("a non-429 error reported a retry time")
	}
}

// TestThrottleHookSeesBackgroundWaits feeds the dashboard and the log.
func TestThrottleHookSeesBackgroundWaits(t *testing.T) {
	var calls atomic.Int32
	reader, _, _ := newThrottledReader(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "4")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{}`))
	})
	var waits []time.Duration
	reader.OnThrottle(func(d time.Duration) { waits = append(waits, d) })
	if _, err := reader.Get(context.Background(), "/produtos", nil); err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 || waits[0] != 4*time.Second {
		t.Fatalf("waits = %v", waits)
	}
}
