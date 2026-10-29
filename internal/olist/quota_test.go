package olist

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func quotaServer(t *testing.T, headers map[string]string, status int, body string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		if status != 0 {
			w.WriteHeader(status)
		}
		if body != "" {
			w.Write([]byte(body))
		}
	}))
}

func quotaClient(t *testing.T, srv *httptest.Server) (*Client, *[]Quota) {
	t.Helper()
	c, err := NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
	if err != nil {
		t.Fatal(err)
	}
	var got []Quota
	c.OnQuota(func(q Quota) { got = append(got, q) })
	return c, &got
}

func TestQuotaCallbackOnSuccess(t *testing.T) {
	srv := quotaServer(t, map[string]string{
		"X-RateLimit-Limit":     "60",
		"X-RateLimit-Remaining": "59",
		"X-RateLimit-Reset":     "30",
	}, 0, `{"ok":true}`)
	defer srv.Close()
	c, got := quotaClient(t, srv)

	before := time.Now()
	if _, err := c.Get(context.Background(), "/produtos", nil); err != nil {
		t.Fatal(err)
	}
	if len(*got) != 1 {
		t.Fatalf("reports = %d, want 1", len(*got))
	}
	q := (*got)[0]
	if q.Limit != 60 || q.Remaining != 59 || q.ResetSeconds != 30 {
		t.Fatalf("quota = %+v, want {60 59 30}", q)
	}
	if q.At.Before(before) || q.At.After(time.Now()) {
		t.Fatalf("quota time = %v, want around now", q.At)
	}
}

func TestQuotaCallbackOnError(t *testing.T) {
	srv := quotaServer(t, map[string]string{
		"X-RateLimit-Limit":     "60",
		"X-RateLimit-Remaining": "0",
		"X-RateLimit-Reset":     "45",
	}, http.StatusTooManyRequests, "")
	defer srv.Close()
	c, got := quotaClient(t, srv)

	_, err := c.Get(context.Background(), "/produtos", nil)
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("err = %v, want the 429", err)
	}
	if len(*got) != 1 || (*got)[0].Remaining != 0 {
		t.Fatalf("reports = %+v, want one exhausted-quota report", *got)
	}
}

func TestQuotaMissingMalformedZero(t *testing.T) {
	cases := []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{"no headers", nil, false},
		{"only limit", map[string]string{"X-RateLimit-Limit": "60"}, false},
		{"malformed limit", map[string]string{"X-RateLimit-Limit": "soon", "X-RateLimit-Remaining": "59", "X-RateLimit-Reset": "30"}, false},
		{"malformed remaining", map[string]string{"X-RateLimit-Limit": "60", "X-RateLimit-Remaining": "many", "X-RateLimit-Reset": "30"}, false},
		{"malformed reset", map[string]string{"X-RateLimit-Limit": "60", "X-RateLimit-Remaining": "59", "X-RateLimit-Reset": "soon"}, false},
		{"zero limit", map[string]string{"X-RateLimit-Limit": "0", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "30"}, false},
		{"negative limit", map[string]string{"X-RateLimit-Limit": "-4", "X-RateLimit-Remaining": "59", "X-RateLimit-Reset": "30"}, false},
		{"negative remaining", map[string]string{"X-RateLimit-Limit": "60", "X-RateLimit-Remaining": "-1", "X-RateLimit-Reset": "30"}, false},
		{"zero remaining reports exhaustion", map[string]string{"X-RateLimit-Limit": "60", "X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "30"}, true},
		{"zero reset reports", map[string]string{"X-RateLimit-Limit": "60", "X-RateLimit-Remaining": "59", "X-RateLimit-Reset": "0"}, true},
		{"padded values parse", map[string]string{"X-RateLimit-Limit": " 60 ", "X-RateLimit-Remaining": "59", "X-RateLimit-Reset": "30"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := quotaServer(t, tc.headers, 0, `{"ok":true}`)
			defer srv.Close()
			c, got := quotaClient(t, srv)
			if _, err := c.Get(context.Background(), "/produtos", nil); err != nil {
				t.Fatal(err)
			}
			if (len(*got) == 1) != tc.want {
				t.Fatalf("reports = %+v, want report = %v", *got, tc.want)
			}
		})
	}
}

func TestNoQuotaCallbackByDefault(t *testing.T) {
	srv := quotaServer(t, map[string]string{
		"X-RateLimit-Limit": "60", "X-RateLimit-Remaining": "59", "X-RateLimit-Reset": "30",
	}, 0, `{"ok":true}`)
	defer srv.Close()
	c, err := NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Get(context.Background(), "/produtos", nil); err != nil {
		t.Fatal(err)
	}
}

// localDenial stands in for a limiter denial without importing the limiter.
type localDenial struct{ d time.Duration }

func (e *localDenial) Error() string                     { return "budget exhausted" }
func (e *localDenial) ThrottleRetryAfter() time.Duration { return e.d }

func TestRetryAfterLocalDenial(t *testing.T) {
	wait, ok := RetryAfter(&localDenial{d: 25 * time.Second})
	if !ok || wait != 25*time.Second {
		t.Fatalf("RetryAfter = %v, %v, want 25s true", wait, ok)
	}
	wrapped := fmt.Errorf("read failed: %w", &localDenial{d: 90 * time.Second})
	if wait, ok := RetryAfter(wrapped); !ok || wait != 90*time.Second {
		t.Fatalf("wrapped RetryAfter = %v, %v, want 90s true", wait, ok)
	}
	if _, ok := RetryAfter(errors.New("boom")); ok {
		t.Fatal("plain error reported a retry time")
	}
	if !strings.Contains((&localDenial{d: time.Second}).Error(), "budget") {
		t.Fatal("denial error lost its message")
	}
}

// notifyingLimiter records 429 notifications while granting every wait.
type notifyingLimiter struct {
	waits int
	notes []time.Duration
}

func (l *notifyingLimiter) Wait(context.Context, bool) error { l.waits++; return nil }
func (l *notifyingLimiter) NoteRateLimited(d time.Duration)  { l.notes = append(l.notes, d) }

func TestReaderNotifiesLimiterOnBackground429(t *testing.T) {
	var calls int
	// The first attempt is throttled, the retry succeeds.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set("Retry-After", "4")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c, err := NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
	if err != nil {
		t.Fatal(err)
	}
	lim := &notifyingLimiter{}
	reader, err := NewLimitedReader(c, lim, false)
	if err != nil {
		t.Fatal(err)
	}
	var slept []time.Duration
	reader.sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	if _, err := reader.Get(context.Background(), "/produtos", nil); err != nil {
		t.Fatal(err)
	}
	if len(lim.notes) != 1 || lim.notes[0] != 4*time.Second {
		t.Fatalf("429 notifications = %v, want one 4s notice", lim.notes)
	}
	if lim.waits != 2 {
		t.Fatalf("budget spent %d times, want 2", lim.waits)
	}
	if len(slept) != 1 || slept[0] != 4*time.Second {
		t.Fatalf("slept %v, want one 4s wait", slept)
	}
}

func TestReaderNotifiesLimiterOnOnDemand429(t *testing.T) {
	srv := quotaServer(t, map[string]string{"X-RateLimit-Reset": "17"}, http.StatusTooManyRequests, "")
	defer srv.Close()
	c, err := NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
	if err != nil {
		t.Fatal(err)
	}
	lim := &notifyingLimiter{}
	reader, err := NewLimitedReader(c, lim, true)
	if err != nil {
		t.Fatal(err)
	}
	reader.sleep = func(context.Context, time.Duration) error { t.Error("an on-demand read slept"); return nil }
	_, err = reader.Get(context.Background(), "/pedidos", nil)
	var he *HTTPError
	if !errors.As(err, &he) || he.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("err = %v, want the 429", err)
	}
	if len(lim.notes) != 1 || lim.notes[0] != 17*time.Second {
		t.Fatalf("429 notifications = %v, want one 17s notice", lim.notes)
	}
	if lim.waits != 1 {
		t.Fatalf("budget spent %d times, want 1", lim.waits)
	}
}
