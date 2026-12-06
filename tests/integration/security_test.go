//go:build integration

package integration

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// raw sends a request line and headers as they are: an HTTP client would clean
// the path.
func (i *instance) raw(target string, headers ...string) response {
	i.env.t.Helper()
	address := strings.TrimPrefix(i.api, "http://")
	conn := must1(net.DialTimeout("tcp", address, wait))(i.env.t)
	defer conn.Close()
	must(i.env.t, conn.SetDeadline(time.Now().Add(wait)))
	if !slices.ContainsFunc(headers, func(h string) bool { return strings.HasPrefix(h, "Host:") }) {
		headers = append(headers, "Host: "+address)
	}
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\n%s\r\nConnection: close\r\n\r\n", target, strings.Join(headers, "\r\n"))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		i.env.t.Fatalf("GET %s: %v", target, err)
	}
	defer res.Body.Close()
	body := must1(io.ReadAll(res.Body))(i.env.t)
	return response{status: res.StatusCode, header: res.Header, body: string(body)}
}

func TestPathTraversalAndForeignHosts(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01", "empresa_02")
	authorization := "Authorization: Bearer " + e.serviceToken

	for _, target := range []string{
		"/v1/produtos/../pedidos",
		"/v1/pedidos/../../v1/pedidos",
		"/v1/produtos/%2e%2e/pedidos",
		"/v1/produtos/%2E%2E%2Fpedidos",
		"/v1/produtos%2f..%2fpedidos",
		"/v1/pedidos/%2e%2e",
		"/v1/produtos/..;/pedidos",
		"/v1/produtos\\..\\pedidos",
		"/v1//pedidos",
		"/v1/./pedidos",
		"/v1//evil.example/pedidos",
		"/v1/http://evil.example/pedidos",
		"/v1/https:%2F%2Fevil.example",
		"/v1/@evil.example",
		"/v1/pedidos/1%3Fx=1",
		"/v1/pedidos/abc",
		"/v1/%2e%2e/pedidos",
		"/v1/produtos%2Fpedidos",
		"//evil.example/v1/pedidos",
		"/x/../v1/pedidos",
		"http://evil.example/v1/pedidos",
		"/v1/pedidos?access_token=" + privateQuery,
		"/v1/pedidos?contas=%2e%2e%2fempresa_01",
		"/v1/segredo",
		"/v1/info/../pedidos",
		"/v1/notas/%31/comprovante",
		"/v1/accounts/empresa_01/pedidos",
	} {
		res := g.raw(target, authorization)
		if res.status < 400 || res.status >= 500 || res.header.Get("Location") != "" {
			t.Errorf("GET %s = %d, location %q: %s", target, res.status, res.header.Get("Location"), res.body)
		}
	}
	for _, header := range []string{
		"Cookie: session=" + privateQuery,
		"Proxy-Authorization: Basic " + privateQuery,
	} {
		res := g.raw("/v1/pedidos?contas=empresa_01", authorization, header)
		e.assertError(res, http.StatusBadRequest, "invalid_request")
	}
	if got := e.olist.callCount(); got != 0 {
		t.Fatalf("upstream calls of refused requests = %d", got)
	}

	// A Host header does not change the upstream, forwarding headers are
	// stripped (D0042), and other caller headers do not reach it.
	res := g.raw("/v1/pedidos?contas=empresa_01", authorization,
		"Host: evil.example",
		"Forwarded: host=evil.example",
		"X-Forwarded-Host: evil.example",
		"X-Forwarded-For: 203.0.113.10",
		"CF-Connecting-IP: 203.0.113.10",
		"CF-Ray: fake-ray",
		"X-Account: empresa_02",
		"X-Private: "+privateQuery,
	)
	e.assertData(res, "empresa_01", "/pedidos")
	calls := e.olist.callsOf("empresa_01")
	if len(calls) != 1 {
		t.Fatalf("upstream calls = %d", len(calls))
	}
	for _, name := range []string{"X-Account", "X-Private", "Cookie", "Forwarded", "X-Forwarded-Host", "X-Forwarded-For", "CF-Connecting-IP", "CF-Ray"} {
		if calls[0].header.Get(name) != "" {
			t.Errorf("the header %s reached the upstream", name)
		}
	}
	if got := calls[0].header.Get("Authorization"); got == "" || strings.Contains(got, e.serviceToken) {
		t.Errorf("upstream Authorization is not the token of the account")
	}
}

func TestServiceAndMetricsCredentials(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	for name, header := range map[string]string{
		"missing":       "",
		"wrong":         "Bearer fake-wrong-token",
		"metrics token": "Bearer " + metricsToken,
		"basic":         "Basic " + e.serviceToken,
	} {
		for _, account := range []string{"empresa_01", "empresa_99"} {
			r := g.read(account, "/pedidos")
			r.header = map[string]string{"Authorization": header}
			res := g.send(r)
			// The answer does not show if the account exists.
			e.assertError(res, http.StatusUnauthorized, "unauthorized")
			if t.Failed() {
				t.Fatalf("case %s", name)
			}
		}
	}
	if got := e.olist.callCount(); got != 0 {
		t.Errorf("upstream calls = %d", got)
	}
	for _, header := range []map[string]string{nil, {"Authorization": "Bearer " + e.serviceToken}} {
		res := g.send(request{url: g.api + "/metrics", header: header})
		if res.status != http.StatusUnauthorized || strings.Contains(res.body, "gateway_") {
			t.Errorf("metrics without their token = %d %s", res.status, res.body)
		}
	}
	g.assertMetrics(`gateway_requests_total{route="unmatched",account="",credential="",status="401",code="unauthorized"} 8`)
}

func TestEachListenerServesItsRoutesOnly(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	both := map[string]string{"Authorization": "Bearer " + e.serviceToken}
	for _, url := range []string{
		g.callback + "/v1/pedidos?contas=empresa_01",
		g.callback + "/healthz",
		g.callback + "/readyz",
		g.callback + "/metrics",
		g.api + "/oauth/callback?state=" + privateQuery,
	} {
		if res := g.send(request{url: url, header: both}); res.status != http.StatusNotFound {
			t.Errorf("%s = %d", strings.Split(url, "?")[0], res.status)
		}
	}
}

// A denied route is refused before the gateway reads its query values, so a
// malformed or repeated value changes nothing and reaches no upstream.
func TestDeniedRequestsIgnoreQueryValues(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	token := e.writer([]string{"empresa_01"}, storage.ModuleGrant{Module: "receivables", Level: catalog.Read})
	for _, tc := range []struct {
		path    string
		queries []string
		status  int
		code    string
	}{
		{"/v1/pedidos?contas=empresa_01", []string{"limit=2", "limit=bad", "limit=%zz", "limit=1&limit=2"},
			http.StatusForbidden, "operation_not_allowed"},
		{"/v1/notas/1/comprovante?contas=empresa_01", []string{"format=pdf", "format=zip", "format=%zz", "format=pdf&format=zip"},
			http.StatusNotFound, "route_not_allowed"},
	} {
		for _, query := range tc.queries {
			e.assertError(g.raw(tc.path+"&"+query, "Authorization: Bearer "+token), tc.status, tc.code)
		}
	}
	if got := e.olist.callCount(); got != 0 {
		t.Fatalf("upstream calls of denied requests = %d", got)
	}
}
