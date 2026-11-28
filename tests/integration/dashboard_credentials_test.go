//go:build integration

package integration

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
)

// TestDashboardCredentialWorkflow manages a credential in the dashboard, uses
// it on the API and watches the use in the dashboard.
func TestDashboardCredentialWorkflow(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_REQUEST_TIMEOUT": "200ms"})
	g := e.start()
	const company, receivables = "empresa_01", "ListarContasReceberAction"
	g.authorize(company)
	_, session := e.operator()
	cookie := &http.Cookie{Name: "gateway_session", Value: session}

	open := func(ctx context.Context, method, path string, form url.Values, status int) *http.Response {
		t.Helper()
		if form != nil {
			form.Set("csrf", admin.SessionCSRF(session))
		}
		req, err := http.NewRequestWithContext(ctx, method, g.callback+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(cookie)
		res, err := client.Transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = res.Body.Close() })
		if res.StatusCode != status {
			t.Fatalf("%s %s = %d, want %d", method, path, res.StatusCode, status)
		}
		return res
	}
	token := ""
	// page reads a dashboard answer. Only the answer that creates a credential
	// holds its token.
	page := func(method, path string, form url.Values, status int, fragments ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), wait)
		defer cancel()
		body, err := io.ReadAll(open(ctx, method, path, form, status).Body)
		if err != nil {
			t.Fatal(err)
		}
		for _, fragment := range fragments {
			if !strings.Contains(string(body), fragment) {
				t.Errorf("%s: missing %q", path, fragment)
			}
		}
		if token != "" {
			e.assertNoSecretsIn("dashboard "+path, string(body), session)
		}
		return string(body)
	}

	created := page(http.MethodPost, "/credentials", url.Values{"name": {"Fictional partner"}}, http.StatusOK, "It is not shown again.")
	found := regexp.MustCompile(`>(olgw_[A-Za-z0-9_-]+)</code>`).FindStringSubmatch(created)
	if found == nil {
		t.Fatal("no token in the answer")
	}
	token = found[1]
	e.tokens = append(e.tokens, token)
	var id string
	if err := e.pool.QueryRow(t.Context(), "SELECT id::text FROM credentials WHERE name='Fictional partner'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	path := "/credentials/" + id

	// Nothing is granted by default.
	e.assertError(g.getAs(token, company, "/contas-receber"), http.StatusNotFound, "account_not_found")
	page(http.MethodPost, path+"/permissions", url.Values{
		"account": {company}, "op": {receivables, "ObterContaReceberAction"},
		admin.FilterField(receivables, "situacao"): {"atrasadas"},
	}, http.StatusSeeOther)
	page(http.MethodGet, path, nil, http.StatusOK, "situacao=atrasadas", "A fixed filter does not limit every route")
	e.assertData(g.getAs(token, company, "/contas-receber"), company, "/contas-receber")

	streamCtx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	live := bufio.NewScanner(open(streamCtx, http.MethodGet, "/log/stream?credential="+id, nil, http.StatusOK).Body)
	live.Buffer(nil, 1<<20)
	await := func(fragment string) {
		t.Helper()
		for live.Scan() {
			if strings.Contains(live.Text(), fragment) {
				return
			}
		}
		t.Fatalf("the live view ended without %q: %v", fragment, live.Err())
	}
	await("Listar contas a receber")
	e.assertError(g.getAs(token, company, "/pedidos"), http.StatusForbidden, "operation_not_allowed")
	await("operation_not_allowed")

	page(http.MethodPost, path+"/rate", url.Values{"rate": {"1"}}, http.StatusSeeOther)
	e.assertData(g.getAs(token, company, "/contas-receber"), company, "/contas-receber")
	e.assertError(g.getAs(token, company, "/contas-receber"), http.StatusTooManyRequests, "rate_limited")
	await("rate_limited")

	page(http.MethodGet, "/log?status=429&account="+company, nil, http.StatusOK, "rate_limited", "Fictional partner")
	page(http.MethodGet, "/usage", nil, http.StatusOK, "Fictional partner", "Fictional "+company, "status=429")

	page(http.MethodPost, path+"/accounts/"+company+"/remove", url.Values{}, http.StatusSeeOther)
	e.assertError(g.getAs(token, company, "/contas-receber"), http.StatusNotFound, "account_not_found")
	page(http.MethodPost, path+"/revoke", url.Values{}, http.StatusSeeOther)
	e.assertError(g.getAs(token, company, "/contas-receber"), http.StatusUnauthorized, "unauthorized")
	page(http.MethodGet, "/audit", nil, http.StatusOK, "Created credential", "Changed access", "Changed rate limit",
		"Removed account access", "Revoked credential", "integration_op", "Fictional partner")

	// An open live view does not delay the stop of the gateway.
	begun := time.Now()
	g.stop()
	if elapsed := time.Since(begun); elapsed > 3*time.Second {
		t.Errorf("the gateway took %v to stop with a live view open", elapsed)
	}
	for live.Scan() {
	}
	if err := live.Err(); err != nil {
		t.Errorf("the live view did not end cleanly: %v", err)
	}
}
