package proxy

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

func TestDeniedRequestIgnoresQueryParameters(t *testing.T) {
	h := newHarness()
	handler := h.handler(t)
	credential := &policy.Credential{ID: "denied", Accounts: map[string]map[string]policy.ModuleGrant{
		"empresa_01": {},
	}}
	for _, tt := range []struct {
		path    string
		queries []string
		want    failure
	}{
		{ordersURL, []string{"limit=2", "limit=bad", "limit=%zz"}, errOperationDenied},
		{"/v1/notas/1/comprovante?contas=empresa_01", []string{"format=pdf", "format=zip", "format=%zz"}, errRouteNotAllowed},
	} {
		for _, query := range tt.queries {
			r := httptest.NewRequest(http.MethodGet, tt.path+"&"+query, nil)
			r = r.WithContext(WithCredential(r.Context(), credential))
			assertError(t, serve(t, handler, r), tt.want)
		}
	}
	if h.upstream.calls() != 0 {
		t.Fatal("a denied request reached Olist")
	}
}
