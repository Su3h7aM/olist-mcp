//go:build integration

package integration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestUpstreamFailures(t *testing.T) {
	e := newEnv(t, nil)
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

		`gateway_requests_total{route="/pedidos",account="empresa_01",credential="partner",status="403",code="permission_denied"} 1`,
	)
}

func assertERPError(t *testing.T, res response, status int) {
	t.Helper()
	if res.status != status || strings.TrimSpace(res.body) != `{"mensagem":"`+privateData+`"}` {
		t.Fatalf("ERP error = %d %s, want HTTP %d and the original body", res.status, res.body, status)
	}
}
