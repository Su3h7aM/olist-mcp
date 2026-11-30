package proxy

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

func TestRefusedRequests(t *testing.T) {
	const base = "/v1"
	tests := map[string]struct {
		method string
		target string
		header string
		want   failure
	}{
		"POST":    {method: "POST", target: ordersURL, want: errMethodNotAllowed},
		"PUT":     {method: "PUT", target: ordersURL, want: errMethodNotAllowed},
		"PATCH":   {method: "PATCH", target: ordersURL, want: errMethodNotAllowed},
		"DELETE":  {method: "DELETE", target: ordersURL, want: errMethodNotAllowed},
		"HEAD":    {method: "HEAD", target: ordersURL, want: errMethodNotAllowed},
		"OPTIONS": {method: "OPTIONS", target: ordersURL, want: errMethodNotAllowed},

		"absolute URL":     {target: "http://other.test" + ordersURL, want: errAbsoluteURL},
		"absolute HTTPS":   {target: "https://api.tiny.com.br" + ordersURL, want: errAbsoluteURL},
		"scheme relative":  {target: "//other.test" + ordersURL, want: errRouteNotAllowed},
		"URL as route":     {target: base + "/http://other.test/pedidos", want: errRouteNotAllowed},
		"encoded URL":      {target: base + "/http%3A%2F%2Fother.test", want: errRouteNotAllowed},
		"user in route":    {target: base + "/@other.test", want: errRouteNotAllowed},
		"traversal":        {target: base + "/../empresa_02/pedidos", want: errRouteNotAllowed},
		"inner traversal":  {target: base + "/pedidos/../contatos", want: errRouteNotAllowed},
		"final traversal":  {target: base + "/pedidos/..", want: errRouteNotAllowed},
		"dot segment":      {target: base + "/./pedidos", want: errRouteNotAllowed},
		"encoded dots":     {target: base + "/%2e%2e/pedidos", want: errRouteNotAllowed},
		"encoded dots up":  {target: base + "/pedidos/%2E%2E", want: errRouteNotAllowed},
		"double encoding":  {target: base + "/pedidos/%252e%252e", want: errRouteNotAllowed},
		"encoded slash":    {target: base + "/pedidos%2f1", want: errRouteNotAllowed},
		"encoded slash up": {target: base + "/pedidos/1%2F..%2F..", want: errRouteNotAllowed},
		"encoded digit":    {target: base + "/pedidos/%31", want: errRouteNotAllowed},
		"encoded letter":   {target: base + "/%70edidos", want: errRouteNotAllowed},
		"backslash":        {target: base + `/pedidos\..`, want: errRouteNotAllowed},
		"encoded NUL":      {target: base + "/pedidos/1%00", want: errRouteNotAllowed},
		"matrix parameter": {target: base + "/pedidos;x", want: errRouteNotAllowed},
		"double slash":     {target: base + "//pedidos", want: errRouteNotAllowed},
		"trailing slash":   {target: base + "/pedidos/", want: errRouteNotAllowed},
		"text ID":          {target: base + "/pedidos/abc", want: errRouteNotAllowed},
		"negative ID":      {target: base + "/pedidos/-1", want: errRouteNotAllowed},
		"huge ID":          {target: base + "/pedidos/123456789012345678901", want: errRouteNotAllowed},
		"unknown route":    {target: base + "/segredos", want: errRouteNotAllowed},
		"longer route":     {target: base + "/pedidos/1/marcadores/2", want: errRouteNotAllowed},
		"document format":  {target: base + "/notas/1/comprovante?contas=empresa_01&format=zip", want: errQuery},
		"letter case":      {target: base + "/Pedidos", want: errRouteNotAllowed},
		"no route":         {target: base, want: errRouteNotAllowed},
		"empty route":      {target: base + "/", want: errRouteNotAllowed},
		"other prefix":     {target: "/v2/accounts/empresa_01/pedidos", want: errRouteNotAllowed},
		"old route":        {target: "/v1/accounts/empresa_01/pedidos", want: errRouteNotAllowed},
		"empty slug":       {target: "/v1/pedidos?contas=", want: errNoAccount},
		"slug letter case": {target: "/v1/pedidos?contas=Empresa_01", want: errNoAccount},
		"slug traversal":   {target: "/v1/pedidos?contas=../", want: errNoAccount},
		"encoded slug":     {target: "/v1/pedidos?contas=%2e%2e", want: errNoAccount},
		"repeated contas":  {target: ordersURL + "&contas=empresa_02", want: errQuery},
		"detail all":       {target: "/v1/pedidos/7", want: errAccountCount},
		"write all":        {method: "POST", target: "/v1/pedidos", want: errMethodNotAllowed},
		"write unknown":    {method: "POST", target: "/v1/pedidos?contas=unknown", want: errNoAccount},

		"bad query escape":  {target: ordersURL + "&nome=%zz", want: errQuery},
		"semicolon query":   {target: ordersURL + "&a=1;b=2", want: errQuery},
		"query fragment":    {target: ordersURL + "&a=1#b", want: errQuery},
		"query token":       {target: ordersURL + "&access_token=x", want: errQuery},
		"encoded token":     {target: ordersURL + "&access%5Ftoken=x", want: errQuery},
		"unknown param":     {target: ordersURL + "&desconhecido=1", want: errQuery},
		"wrong case param":  {target: base + "/contas-receber?Situacao=aberto", want: errQuery},
		"bracketed alias":   {target: base + "/contas-receber?situacao[]=aberto", want: errQuery},
		"param on no-query": {target: orderURL + "&limit=1", want: errQuery},
		"duplicate scalar":  {target: ordersURL + "&limit=10&limit=20", want: errQuery},
		"invalid integer":   {target: ordersURL + "&limit=abc", want: errQuery},
		"invalid enum":      {target: base + "/contas-receber?situacao=invalida", want: errQuery},
		"empty enum value":  {target: base + "/contas-receber?situacao=", want: errQuery},

		"Authorization":       {target: ordersURL, header: "Authorization", want: errCallerHeader},
		"lower authorization": {target: ordersURL, header: "authorization", want: errCallerHeader},
		"Proxy-Authorization": {target: ordersURL, header: "Proxy-Authorization", want: errCallerHeader},
		"Cookie":              {target: ordersURL, header: "Cookie", want: errCallerHeader},
	}
	h := newHarness()
	handler := h.handler(t)
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			method := tc.method
			if method == "" {
				method = http.MethodGet
			}
			r := httptest.NewRequest(method, tc.target, nil)
			if tc.header != "" {
				r.Header.Set(tc.header, "caller-value")
			}
			w := serve(t, handler, r)
			assertError(t, w, tc.want)
			if allow := w.Header().Get("Allow"); (allow == "GET") != (tc.want == errMethodNotAllowed) {
				t.Errorf("Allow = %q", allow)
			}
		})
	}
	if h.upstream.calls() != 0 || h.tokens.calls != 0 {
		t.Errorf("a refused request reached the upstream (%d) or the tokens (%d)", h.upstream.calls(), h.tokens.calls)
	}
}

func TestValidQueryArrayItems(t *testing.T) {
	op := catalog.Operation{
		ID: "TestOp",
		Query: []catalog.Parameter{
			{Name: "ids", Type: "integer", Array: true},
			{Name: "status", Type: "string", Array: true, Enum: []string{"ok", "pending"}},
			{Name: "limit", Type: "integer", Array: false},
		},
	}
	for _, raw := range []string{
		"",
		"ids=1&ids=2",
		"status=ok&status=pending&limit=10",
	} {
		values, _ := url.ParseQuery(raw)
		if policy.ValidateParameters(op, values) != nil {
			t.Errorf("validQuery(%q) = false, want true", raw)
		}
	}
	for _, raw := range []string{
		"ids=1&ids=abc",
		"ids[]=1",
		"status=ok&status=bad",
		"limit=1&limit=2",
		"Limit=1",
		"unknown=1",
	} {
		values, _ := url.ParseQuery(raw)
		if policy.ValidateParameters(op, values) == nil {
			t.Errorf("validQuery(%q) = true, want false", raw)
		}
	}
}

func TestForwardsOnlyAllowedParts(t *testing.T) {
	h := newHarness()
	r := httptest.NewRequest(http.MethodGet, ordersURL+"&nomeCliente=a%20b&marcadores=x&marcadores=y", nil)
	r.Host = "other.test"
	for name, value := range map[string]string{
		"Accept":            "application/json",
		"Accept-Encoding":   "br",
		"User-Agent":        "caller",
		"X-Api-Key":         "caller-key",
		"X-Original-Host":   "other.test",
		"Forwarded":         "for=203.0.113.10;proto=https",
		"X-Forwarded-For":   "203.0.113.10",
		"X-Forwarded-Host":  "other.test",
		"X-Forwarded-Proto": "https",
		"CF-Connecting-IP":  "203.0.113.10",
		"CF-Ray":            "fake-ray",
	} {
		r.Header.Set(name, value)
	}
	if w := serve(t, h.handler(t), r); w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body)
	}

	sent := h.upstream.requests[0]
	if got, want := sent.URL.String(), "https://olist.test/public-api/v3/pedidos?marcadores=x&marcadores=y&nomeCliente=a+b"; got != want {
		t.Errorf("URL = %s, want %s", got, want)
	}
	if sent.Host != "olist.test" || sent.Method != http.MethodGet {
		t.Errorf("request = %s, host %s", sent.Method, sent.Host)
	}
	want := http.Header{"Accept": {"application/json"}, "Authorization": {"Bearer " + tokenPrefix + "1"}}
	if got := sent.Header; len(got) != len(want) || got.Get("Accept") != want.Get("Accept") || got.Get("Authorization") != want.Get("Authorization") {
		t.Errorf("headers = %v, want %v", got, want)
	}
}

func TestDeniedRequestIgnoresQueryParameters(t *testing.T) {
	h := newHarness()
	handler := h.handler(t)
	credential := &policy.Credential{ID: "denied", Accounts: map[string]map[catalog.Scope]policy.Grant{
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
