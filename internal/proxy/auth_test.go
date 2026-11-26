package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestMissingCredentialFailsClosed(t *testing.T) {
	h := newHarness()
	w := httptest.NewRecorder()
	h.handler(t).ServeHTTP(w, httptest.NewRequest(http.MethodGet, ordersURL, nil))
	assertError(t, w, errUnauthorized)
	if h.upstream.calls() != 0 {
		t.Fatalf("upstream calls = %d", h.upstream.calls())
	}
}

func TestCredentialAuthorizationAndFixedFilters(t *testing.T) {
	partner := &Credential{
		ID:          "cred-partner",
		Name:        "partner",
		TokenPrefix: "olgw_12345678",
		Accounts: map[string]struct{}{
			"empresa_01": {},
		},
		Operations: map[string]OperationGrant{
			"ListarContasReceberAction": {
				OperationID: "ListarContasReceberAction",
				Method:      http.MethodGet,
				FixedFilters: map[string][]string{
					"situacao": {"atrasadas"},
				},
			},
		},
	}

	reqWithCred := func(target string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, target, nil)
		return r.WithContext(WithCredential(r.Context(), partner))
	}

	t.Run("granted operation applies fixed filter", func(t *testing.T) {
		h := newHarness()
		var gotReport Report
		h.options.Report = func(_ context.Context, r Report) { gotReport = r }
		w := serve(t, h.handler(t), reqWithCred("/v1/accounts/empresa_01/contas-receber?limit=25"))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", w.Code, w.Body)
		}
		gotQuery, err := url.ParseQuery(h.upstream.requests[0].URL.RawQuery)
		if err != nil {
			t.Fatal(err)
		}
		if gotQuery.Get("situacao") != "atrasadas" || gotQuery.Get("limit") != "25" {
			t.Fatalf("upstream query = %v", gotQuery)
		}
		if !reflect.DeepEqual(gotReport.FixedFilters, map[string][]string{"situacao": {"atrasadas"}}) {
			t.Fatalf("report fixed filters = %v", gotReport.FixedFilters)
		}
	})

	t.Run("caller sending fixed filter parameter gets 403", func(t *testing.T) {
		h := newHarness()
		for _, q := range []string{"?situacao=pago", "?situacao=atrasadas"} {
			w := serve(t, h.handler(t), reqWithCred("/v1/accounts/empresa_01/contas-receber"+q))
			assertError(t, w, errFilterOverride)
		}
		if h.upstream.calls() != 0 {
			t.Fatalf("upstream calls = %d", h.upstream.calls())
		}
	})

	t.Run("caller sending alias or wrong-case fixed filter gets 400", func(t *testing.T) {
		h := newHarness()
		for _, q := range []string{"?Situacao=aberto", "?situacao[]=aberto", "?situacao="} {
			w := serve(t, h.handler(t), reqWithCred("/v1/accounts/empresa_01/contas-receber"+q))
			assertError(t, w, errQuery)
		}
		if h.upstream.calls() != 0 {
			t.Fatalf("upstream calls = %d", h.upstream.calls())
		}
	})

	t.Run("ungranted operation gets 403", func(t *testing.T) {
		h := newHarness()
		w := serve(t, h.handler(t), reqWithCred("/v1/accounts/empresa_01/pedidos"))
		assertError(t, w, errOperationDenied)
		if h.upstream.calls() != 0 {
			t.Fatalf("upstream calls = %d", h.upstream.calls())
		}
	})

	t.Run("ungranted account matches unknown account exactly", func(t *testing.T) {
		h := newHarness()
		handler := h.handler(t)
		denied := serve(t, handler, reqWithCred("/v1/accounts/empresa_02/contas-receber"))
		unknown := serve(t, handler, reqWithCred("/v1/accounts/empresa_99/contas-receber"))
		if denied.Code != unknown.Code || denied.Body.String() != unknown.Body.String() || !reflect.DeepEqual(denied.Header(), unknown.Header()) {
			t.Fatalf("denied = (%d, %v, %q) != unknown = (%d, %v, %q)",
				denied.Code, denied.Header(), denied.Body.String(),
				unknown.Code, unknown.Header(), unknown.Body.String())
		}
		assertError(t, denied, errNoAccount)
	})
}

func TestPerCredentialRateLimit(t *testing.T) {
	h := newHarness()
	h.options.Timeout = 100 * time.Millisecond
	handler := h.handler(t)

	limited := &Credential{
		ID:            "cred-slow",
		Name:          "slow",
		TokenPrefix:   "olgw_slow1234",
		RatePerMinute: 1, // 1 request per minute -> 60s wait on 2nd request
		Accounts:      map[string]struct{}{"empresa_01": {}},
		Operations: map[string]OperationGrant{
			"ListarPedidosAction": {OperationID: "ListarPedidosAction", Method: http.MethodGet},
		},
	}
	other := &Credential{
		ID:          "cred-fast",
		Name:        "fast",
		TokenPrefix: "olgw_fast1234",
		Accounts:    map[string]struct{}{"empresa_01": {}},
		Operations: map[string]OperationGrant{
			"ListarPedidosAction": {OperationID: "ListarPedidosAction", Method: http.MethodGet},
		},
	}

	r1 := httptest.NewRequest(http.MethodGet, ordersURL, nil)
	r1 = r1.WithContext(WithCredential(r1.Context(), limited))
	if w := serve(t, handler, r1); w.Code != http.StatusOK {
		t.Fatalf("first request = %d: %s", w.Code, w.Body)
	}

	r2 := httptest.NewRequest(http.MethodGet, ordersURL, nil)
	r2 = r2.WithContext(WithCredential(r2.Context(), limited))
	w2 := serve(t, handler, r2)
	assertError(t, w2, errRateLimited)
	if w2.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After on per-credential rate limit")
	}

	// Another credential on the same account is unaffected.
	r3 := httptest.NewRequest(http.MethodGet, ordersURL, nil)
	r3 = r3.WithContext(WithCredential(r3.Context(), other))
	if w := serve(t, handler, r3); w.Code != http.StatusOK {
		t.Fatalf("other credential = %d: %s", w.Code, w.Body)
	}
}
