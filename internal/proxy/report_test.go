package proxy

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

// reportOf serves one request and returns the only report of it.
func reportOf(t *testing.T, h *harness, r *http.Request) Report {
	t.Helper()
	var reports []Report
	h.options.Report = func(_ context.Context, report Report) { reports = append(reports, report) }
	w := serve(t, h.handler(t), r)
	if len(reports) != 1 {
		t.Fatalf("reports = %d, want 1", len(reports))
	}
	if reports[0].Status != w.Code {
		t.Errorf("reported status = %d, response = %d", reports[0].Status, w.Code)
	}
	return reports[0]
}

func TestReport(t *testing.T) {
	cause := errors.New("fake failure")
	for name, tc := range map[string]struct {
		method, target string
		change         func(*harness)
		want           Report
	}{
		"success": {
			target: orderURL,
			want:   Report{Account: "empresa_01", RequestedAccount: "empresa_01", Route: "/pedidos/{idPedido}", OperationID: "ObterPedidoAction", Status: 200, Attempts: 1},
		},
		"method": {
			method: http.MethodPost, target: ordersURL,
			want: Report{RequestedAccount: "empresa_01", Route: "/pedidos", OperationID: "CriarPedidoAction", Status: 405, Code: "method_not_allowed"},
		},
		"route": {
			target: "/v1/segredo?contas=empresa_01",
			want:   Report{Status: 404, Code: "route_not_allowed"},
		},
		"query": {
			target: ordersURL + "&access_token=x",
			want:   Report{RequestedAccount: "empresa_01", Route: "/pedidos", OperationID: "ListarPedidosAction", Status: 400, Code: "invalid_request"},
		},
		"unknown account": {
			target: "/v1/pedidos?contas=empresa_99",
			want:   Report{RequestedAccount: "empresa_99", Route: "/pedidos", OperationID: "ListarPedidosAction", Status: 404, Code: "account_not_found"},
		},
		"inactive account": {
			target: "/v1/pedidos?contas=empresa_02",
			want:   Report{Account: "empresa_02", RequestedAccount: "empresa_02", Route: "/pedidos", OperationID: "ListarPedidosAction", Status: 409, Code: "account_not_authorized"},
		},
		"lookup failure": {
			target: ordersURL,
			change: func(h *harness) { h.accounts.err = cause },
			want:   Report{RequestedAccount: "empresa_01", Route: "/pedidos", OperationID: "ListarPedidosAction", Status: 500, Code: "internal_error", Cause: cause},
		},
		"token failure": {
			target: ordersURL,
			change: func(h *harness) { h.tokens.tokenErr = cause },
			want:   Report{Account: "empresa_01", RequestedAccount: "empresa_01", Route: "/pedidos", OperationID: "ListarPedidosAction", Status: 503, Code: "token_unavailable", Cause: cause},
		},
		"retries after a 401": {
			target: ordersURL,
			change: func(h *harness) {
				h.upstream.replies = []reply{{status: 401}, {status: 500}, {err: cause}}
			},
			want: Report{Account: "empresa_01", RequestedAccount: "empresa_01", Route: "/pedidos", OperationID: "ListarPedidosAction", Status: 502, Code: "upstream_unavailable", Attempts: 4, Cause: cause},
		},
		"no budget, so no attempt": {
			target: ordersURL,
			change: func(h *harness) {
				h.upstream.replies = []reply{{status: 429, headers: []string{"Retry-After", "3600"}}}
			},
			want: Report{Account: "empresa_01", RequestedAccount: "empresa_01", Route: "/pedidos", OperationID: "ListarPedidosAction", Status: 429, Code: "rate_limited", Attempts: 1, RateLimited: 1},
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness()
				if tc.change != nil {
					tc.change(h)
				}
				method := tc.method
				if method == "" {
					method = http.MethodGet
				}
				got := reportOf(t, h, httptest.NewRequest(method, tc.target, nil))
				if tc.want.Attempts > 0 || name == "token failure" {
					tc.want.ReadSource = SourceLive
				}
				if !errors.Is(got.Cause, tc.want.Cause) && tc.want.Cause != nil {
					t.Errorf("cause = %v, want %v", got.Cause, tc.want.Cause)
				}
				got.Cause, tc.want.Cause = nil, nil
				if !reflect.DeepEqual(got, tc.want) {
					t.Errorf("report = %+v, want %+v", got, tc.want)
				}
			})
		})
	}
}

func TestRetryAfterDateUsesTheClock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		date := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
		h := newHarness(reply{status: 503, headers: []string{"Retry-After", date.Format(http.TimeFormat)}})
		h.options.Now = func() time.Time { return date.Add(-90 * time.Second) }
		w := get(t, h.handler(t), ordersURL)
		// The wait passes the request deadline, so the caller gets it.
		if got := w.Header().Get("Retry-After"); got != date.Format(http.TimeFormat) {
			t.Errorf("Retry-After = %q, want %s", got, date.Format(http.TimeFormat))
		}
	})
}

func TestWriteUnauthorized(t *testing.T) {
	w := httptest.NewRecorder()
	report := WriteUnauthorized(w)
	assertError(t, w, errUnauthorized)
	if report.Status != http.StatusUnauthorized || report.Code != "unauthorized" || w.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Errorf("report = %+v, header = %q", report, w.Header().Get("WWW-Authenticate"))
	}
	w = httptest.NewRecorder()
	WriteInternalError(w)
	assertError(t, w, errInternal)
}
