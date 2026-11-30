//go:build integration

package integration

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestUpstreamFailures(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_UPSTREAM_TIMEOUT": "200ms"})
	g := e.start()
	g.authorize(companies...)

	var followed atomic.Int32
	trap := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	t.Cleanup(trap.Close)

	status := func(code int) fault { return fault{status: code} }
	for name, tc := range map[string]struct {
		company string
		faults  []fault
		status  int
		code    string // empty for success
		calls   int
	}{
		"403":              {"empresa_01", []fault{status(403)}, 403, "erp", 1},
		"429 then success": {"empresa_02", []fault{{status: 429, headers: map[string]string{"Retry-After": "0"}}}, 200, "", 2},
		"500 then success": {"empresa_03", []fault{status(500)}, 200, "", 2},
		"503 always":       {"empresa_04", []fault{status(503), status(503), status(503)}, 503, "erp", 3},
		"timeout":          {"empresa_05", []fault{{hang: true}, {hang: true}, {hang: true}}, 504, "upstream_timeout", 3},
		"redirect": {"empresa_06", []fault{{status: 302, headers: map[string]string{"Location": trap.URL + "/pedidos"}}},
			502, "upstream_invalid_response", 1},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(e.olist.callsOf(tc.company))
			e.olist.script(tc.company, tc.faults...)
			res := g.get(tc.company, "/pedidos")
			if tc.code == "" {
				e.assertData(res, tc.company, "/pedidos")
			} else if tc.code == "erp" {
				assertERPError(t, res, tc.status)
			} else {
				e.assertError(res, tc.status, tc.code)
			}
			if location := res.header.Get("Location"); location != "" {
				t.Errorf("Location = %q", location)
			}
			if got := len(e.olist.callsOf(tc.company)) - before; got != tc.calls {
				t.Errorf("upstream calls = %d, want %d", got, tc.calls)
			}
		})
	}
	if followed.Load() != 0 {
		t.Error("the gateway followed a redirect")
	}
	// All accounts still work after their failures.
	for _, company := range companies {
		e.assertData(g.get(company, "/pedidos"), company, "/pedidos")
		if state := e.status(company); state != "active" {
			t.Errorf("%s: status = %s", company, state)
		}
	}
	g.assertMetrics(
		`gateway_upstream_limit_responses_total{account="empresa_02"} 1`,
		`gateway_requests_total{route="/pedidos",account="empresa_05",credential="partner",status="504",code="upstream_timeout"} 1`,
		`gateway_requests_total{route="/pedidos",account="empresa_01",credential="partner",status="403",code="permission_denied"} 1`,
	)
}

func TestALimitedAccountDoesNotBlockTheOthers(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01", "empresa_02")

	// The wait is longer than the request, so the gateway answers at once.
	e.olist.script("empresa_01", fault{status: 429, headers: map[string]string{"Retry-After": "60"}})
	for index := range 2 {
		res := g.get("empresa_01", "/pedidos")
		if index == 0 {
			assertERPError(t, res, http.StatusTooManyRequests)
		} else {
			e.assertError(res, http.StatusTooManyRequests, "rate_limited")
		}
		if res.header.Get("Retry-After") == "" {
			t.Error("no Retry-After")
		}
	}
	if got := len(e.olist.callsOf("empresa_01")); got != 1 {
		t.Errorf("upstream calls of the blocked account = %d, want 1", got)
	}
	e.assertData(g.get("empresa_02", "/pedidos"), "empresa_02", "/pedidos")
	g.assertMetrics(
		`gateway_upstream_limit_responses_total{account="empresa_01"} 1`,
		`gateway_upstream_limit_responses_total{account="empresa_02"} 0`,
		`gateway_upstream_attempts_total{account="empresa_01"} 1`,
	)
}

func assertERPError(t *testing.T, res response, status int) {
	t.Helper()
	if res.status != status || strings.TrimSpace(res.body) != `{"mensagem":"`+privateData+`"}` {
		t.Fatalf("ERP error = %d %s, want HTTP %d and the original body", res.status, res.body, status)
	}
}

func TestWaitForTheBudgetShowsInTheMetrics(t *testing.T) {
	// A one-second refill lets the burst run out even on a slow test host.
	e := newEnv(t, map[string]string{"GATEWAY_BUDGET_DEFAULT_READ_PERCENT": "100", "GATEWAY_BUDGET_BURST": "2"})
	e.olist.setLimit("empresa_01", "60")
	g := e.start()
	g.authorize("empresa_01")
	for range 3 {
		e.assertData(g.get("empresa_01", "/pedidos"), "empresa_01", "/pedidos")
	}
	text := g.metrics()
	for _, name := range []string{"gateway_budget_waits_total", "gateway_budget_wait_seconds_total"} {
		line := name + `{account="empresa_01"} `
		if !strings.Contains(text, line) || strings.Contains(text, line+"0\n") {
			t.Errorf("no budget wait in %s:\n%s", name, text)
		}
	}
}

// eventually waits for a condition that another goroutine makes true.
func eventually(t *testing.T, what string, condition func() bool) {
	t.Helper()
	for deadline := time.Now().Add(wait); !condition(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
	}
}

func TestCancellationOfTheCaller(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")

	e.olist.script("empresa_01", fault{hang: true})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := g.read("empresa_01", "/pedidos")
	r.ctx = ctx
	canceled := make(chan response, 1)
	go func() { canceled <- try(r) }()
	await(t, e.olist.arrived)
	cancel()
	if res := await(t, canceled); res.err == nil {
		t.Errorf("canceled request = %d", res.status)
	}
	await(t, e.olist.ended) // the cancellation reached the upstream
	eventually(t, "the log line of the canceled request", func() bool {
		return strings.Contains(e.logs.String(), `"code":"request_canceled"`)
	})
	e.assertData(g.get("empresa_01", "/pedidos"), "empresa_01", "/pedidos")
	if got := len(e.olist.callsOf("empresa_01")); got != 2 {
		t.Errorf("upstream calls = %d: the gateway retried a canceled request", got)
	}
}

func TestGracefulShutdown(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")

	release := make(chan struct{})
	e.olist.script("empresa_01", fault{hang: true, release: release})
	read := g.read("empresa_01", "/pedidos")
	inFlight := make(chan response, 1)
	go func() { inFlight <- try(read) }()
	await(t, e.olist.arrived)

	g.cancel()
	for _, base := range []string{g.api, g.callback} {
		eventually(t, "the listener closes", func() bool {
			conn, err := net.DialTimeout("tcp", strings.TrimPrefix(base, "http://"), time.Second)
			if err == nil {
				conn.Close()
			}
			return err != nil
		})
	}
	select {
	case <-g.stopped:
		t.Fatal("the gateway stopped with a request in flight")
	default:
	}
	close(release)
	res := await(t, inFlight)
	if res.err != nil {
		t.Fatal(res.err)
	}
	e.assertData(res, "empresa_01", "/pedidos")
	await(t, g.stopped)
	if g.err != nil {
		t.Errorf("Serve = %v", g.err)
	}
}

func TestDatabaseOutage(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	g.pool.Close()

	if res := g.send(request{url: g.api + "/healthz"}); res.status != http.StatusOK {
		t.Errorf("liveness = %d", res.status)
	}
	if res := g.send(request{url: g.api + "/readyz"}); res.status != http.StatusServiceUnavailable {
		t.Errorf("readiness = %d %s", res.status, res.body)
	}
	e.assertError(g.get("empresa_01", "/pedidos"), http.StatusInternalServerError, "internal_error")
	if !strings.Contains(g.metrics(), "\ngateway_account_scrape_success 0\n") {
		t.Error("the scrape does not report the failure")
	}
	g.stop() // the lines are written after the answers
	for _, entry := range e.logs.entries(t, "request") {
		if entry["code"] == "internal_error" {
			if cause, _ := entry["cause"].(string); cause == "" {
				t.Errorf("no cause in %v", entry)
			}
		}
	}
}
