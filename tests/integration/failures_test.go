//go:build integration

package integration

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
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

// A failed request is classified, and its error holds no token and no query.
func TestOlistClientFailures(t *testing.T) {
	hang := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(hang.Close)
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	const token = "fake-client-failure-token"
	for name, tc := range map[string]struct {
		ctx     context.Context
		baseURL string
		want    error
	}{
		"timeout":  {t.Context(), hang.URL, olist.ErrTimeout},
		"refused":  {t.Context(), closed.URL, olist.ErrTransport},
		"canceled": {canceled, hang.URL, context.Canceled},
	} {
		c := must1(olist.New(olist.Config{BaseURL: tc.baseURL, Timeout: 50 * time.Millisecond, MaxResponseBytes: 1 << 10}))(t)
		_, err := c.Get(tc.ctx, olist.Request{Path: "/info", RawQuery: "cpfCnpj=00000000000", Token: token})
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: error = %v, want %v", name, err, tc.want)
			continue
		}
		for _, secret := range []string{token, "cpfCnpj", "00000000000"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: error %q contains %q", name, err, secret)
			}
		}
	}
}

func assertERPError(t *testing.T, res response, status int) {
	t.Helper()
	if res.status != status || strings.TrimSpace(res.body) != `{"mensagem":"`+privateData+`"}` {
		t.Fatalf("ERP error = %d %s, want HTTP %d and the original body", res.status, res.body, status)
	}
}
