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
)

// raw sends a request line and headers as they are: an HTTP client would clean
// the path.
func (i *instance) raw(target string, headers ...string) response {
	i.env.t.Helper()
	address := strings.TrimPrefix(i.api, "http://")
	conn, err := net.DialTimeout("tcp", address, wait)
	if err != nil {
		i.env.t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(wait)); err != nil {
		i.env.t.Fatal(err)
	}
	if !slices.ContainsFunc(headers, func(h string) bool { return strings.HasPrefix(h, "Host:") }) {
		headers = append(headers, "Host: "+address)
	}
	fmt.Fprintf(conn, "GET %s HTTP/1.1\r\n%s\r\nConnection: close\r\n\r\n", target, strings.Join(headers, "\r\n"))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		i.env.t.Fatalf("GET %s: %v", target, err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		i.env.t.Fatal(err)
	}
	return response{status: res.StatusCode, header: res.Header, body: string(body)}
}

func TestPathTraversalAndForeignHosts(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01", "empresa_02")
	authorization := "Authorization: Bearer " + e.serviceToken

	for _, target := range []string{
		"/v1/accounts/empresa_01/../empresa_02/pedidos",
		"/v1/accounts/empresa_01/pedidos/../../empresa_02/pedidos",
		"/v1/accounts/empresa_01/%2e%2e/empresa_02/pedidos",
		"/v1/accounts/empresa_01/%2E%2E%2Fempresa_02%2Fpedidos",
		"/v1/accounts/empresa_01/pedidos%2f..%2f..%2fempresa_02%2fpedidos",
		"/v1/accounts/empresa_01/pedidos/%2e%2e",
		"/v1/accounts/empresa_01/..;/empresa_02/pedidos",
		"/v1/accounts/empresa_01\\..\\empresa_02/pedidos",
		"/v1/accounts/empresa_01//pedidos",
		"/v1/accounts/empresa_01/./pedidos",
		"/v1/accounts/empresa_01//evil.example/pedidos",
		"/v1/accounts/empresa_01/http://evil.example/pedidos",
		"/v1/accounts/empresa_01/https:%2F%2Fevil.example",
		"/v1/accounts/empresa_01/@evil.example",
		"/v1/accounts/empresa_01/pedidos/1%3Fx=1",
		"/v1/accounts/empresa_01/pedidos/abc",
		"/v1/accounts/%2e%2e/pedidos",
		"/v1/accounts/empresa_01%2Fpedidos",
		"//evil.example/v1/accounts/empresa_01/pedidos",
		"/x/../v1/accounts/empresa_01/pedidos",
		"http://evil.example/v1/accounts/empresa_01/pedidos",
		"/v1/accounts/empresa_01/pedidos?access_token=" + privateQuery,
		"/v1/accounts/empresa_01/segredo",
		"/v1/accounts/empresa_01/info/../pedidos",
		"/v1/accounts/empresa_01/notas/1/comprovante",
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
		res := g.raw("/v1/accounts/empresa_01/pedidos", authorization, header)
		e.assertError(res, http.StatusBadRequest, "invalid_request")
	}
	if got := e.olist.callCount(); got != 0 {
		t.Fatalf("upstream calls of refused requests = %d", got)
	}

	// A Host header does not change the upstream, forwarding headers are
	// stripped (D0042), and other caller headers do not reach it.
	res := g.raw("/v1/accounts/empresa_01/pedidos", authorization,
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

func TestOnlyReads(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions} {
		r := g.read("empresa_01", "/pedidos")
		r.method = method
		if res := g.send(r); res.status != http.StatusMethodNotAllowed {
			t.Errorf("%s = %d", method, res.status)
		}
	}
	if got := e.olist.callCount(); got != 0 {
		t.Errorf("upstream calls = %d", got)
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

func TestWithoutAMetricsToken(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_METRICS_TOKEN_FILE": ""})
	g := e.start()
	for _, token := range []string{"", e.serviceToken, metricsToken} {
		res := g.send(request{url: g.api + "/metrics", header: map[string]string{"Authorization": "Bearer " + token}})
		if res.status != http.StatusNotFound {
			t.Errorf("metrics = %d", res.status)
		}
	}
}

func TestEachListenerServesItsRoutesOnly(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	both := map[string]string{"Authorization": "Bearer " + e.serviceToken}
	for _, url := range []string{
		g.callback + "/v1/accounts/empresa_01/pedidos",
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

func TestOneLogLineForEachProxiedRequest(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	e.olist.script("empresa_01", fault{status: 500})
	r := g.read("empresa_01", "/pedidos/987654")
	res := g.send(r)
	e.assertData(res, "empresa_01", "/pedidos/987654")
	g.stop() // the line is written after the answer

	var lines []map[string]any
	for _, entry := range e.logs.entries(t, "request") {
		if entry["route"] != "oauth_callback" {
			lines = append(lines, entry)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("log lines = %v", lines)
	}
	for key, want := range map[string]any{
		"request_id": res.header.Get("X-Request-Id"), "account": "empresa_01", "route": "/pedidos/{idPedido}",
		"status": float64(200), "attempts": float64(2), "code": "",
	} {
		if lines[0][key] != want {
			t.Errorf("%s = %v, want %v", key, lines[0][key], want)
		}
	}
	if strings.Contains(e.logs.String(), "987654") {
		t.Error("the log holds the raw path")
	}
}
