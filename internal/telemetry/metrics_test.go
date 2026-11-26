package telemetry

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func output(t *testing.T, r *Registry) string {
	t.Helper()
	var b strings.Builder
	if err := r.Write(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestWrite(t *testing.T) {
	r := NewRegistry()
	requests := r.NewCounter("requests_total", "Requests.", "account", "status")
	latency := r.NewHistogram("latency_seconds", "Latency.", []float64{0.5, 1}, "route")
	r.NewCounter("idle_total", "Never used.")
	r.Register(func(context.Context) []Family {
		return []Family{{Name: "up", Help: "Line one\nback\\slash", Kind: KindGauge, Samples: []Sample{{Value: 1}}}}
	})

	requests.Add(1, "empresa_02", "200")
	requests.Add(1, "empresa_01", "429")
	requests.Add(2, "empresa_02", "200")
	for _, v := range []float64{0.25, 0.5, 0.75, 3} {
		latency.Observe(v, "a\"b\\c\nd")
	}

	want := `# HELP requests_total Requests.
# TYPE requests_total counter
requests_total{account="empresa_01",status="429"} 1
requests_total{account="empresa_02",status="200"} 3
# HELP latency_seconds Latency.
# TYPE latency_seconds histogram
latency_seconds_bucket{route="a\"b\\c\nd",le="0.5"} 2
latency_seconds_bucket{route="a\"b\\c\nd",le="1"} 3
latency_seconds_bucket{route="a\"b\\c\nd",le="+Inf"} 4
latency_seconds_sum{route="a\"b\\c\nd"} 4.5
latency_seconds_count{route="a\"b\\c\nd"} 4
# HELP idle_total Never used.
# TYPE idle_total counter
# HELP up Line one\nback\\slash
# TYPE up gauge
up 1
`
	if got := output(t, r); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

func TestServeHTTP(t *testing.T) {
	r := NewRegistry()
	r.NewCounter("requests_total", "Requests.").Add(1)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if got := w.Header().Get("Content-Type"); got != "text/plain; version=0.0.4; charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if !strings.Contains(w.Body.String(), "requests_total 1\n") {
		t.Errorf("body = %q", w.Body)
	}
}

func TestWrongLabelCountPanics(t *testing.T) {
	c := NewRegistry().NewCounter("requests_total", "Requests.", "account")
	defer func() {
		if recover() == nil {
			t.Error("no panic")
		}
	}()
	c.Add(1)
}

func TestConcurrentUse(t *testing.T) {
	r := NewRegistry()
	counter := r.NewCounter("requests_total", "Requests.", "account")
	histogram := r.NewHistogram("latency_seconds", "Latency.", []float64{1})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 100 {
				counter.Add(1, "empresa_01")
				histogram.Observe(0.1)
				output(t, r)
			}
		})
	}
	wg.Wait()
	got := output(t, r)
	for _, line := range []string{`requests_total{account="empresa_01"} 2000`, "latency_seconds_count 2000"} {
		if !strings.Contains(got, line+"\n") {
			t.Errorf("missing %q in:\n%s", line, got)
		}
	}
}
