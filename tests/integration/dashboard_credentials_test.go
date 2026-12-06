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
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

// TestDashboardCredentialWorkflow manages a credential in the dashboard, uses
// it on the API and watches the use in the dashboard.
func TestDashboardCredentialWorkflow(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_REQUEST_TIMEOUT": "200ms"})
	g := e.start()
	const company, otherCompany, receivables = "empresa_01", "empresa_02", "ListarContasReceberAction"
	g.authorize(company, otherCompany)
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
	const createOrder = "CriarPedidoAction"
	// A grant with a write waits for the operator.
	grant := url.Values{
		"account": {company}, "level.receivables": {"receivables.read"}, "level.orders": {"orders.insert_edit"},
		admin.FilterField(receivables, "situacao"): {"atrasadas"},
	}
	asked := page(http.MethodPost, path+"/permissions", grant, http.StatusOK, "change data in Olist?", "Adds 1 module with insert/edit access")
	e.assertError(g.getAs(token, company, "/contas-receber"), http.StatusNotFound, "account_not_found")
	grant.Set("confirm", confirmToken(t, asked))
	page(http.MethodPost, path+"/permissions", grant, http.StatusSeeOther)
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
	// Insert/edit includes read; a module without a level stays closed.
	e.assertData(g.getAs(token, company, "/pedidos"), company, "/pedidos")
	e.assertError(g.getAs(token, company, "/produtos"), http.StatusForbidden, "operation_not_allowed")
	await("operation_not_allowed")

	page(http.MethodPost, path+"/permissions", url.Values{"account": {otherCompany}, "level.receivables": {"receivables.read"}}, http.StatusSeeOther)
	const key, body = "dashboard-order-fixture", `{}`
	create := func(account, key string) response {
		return g.send(g.writeRequest(token, account, http.MethodPost, "/pedidos", key, body))
	}
	e.assertError(create(otherCompany, key), http.StatusForbidden, "operation_not_allowed")
	e.assertError(g.send(g.writeRequest(token, company, http.MethodDelete, "/orcamentos/1", key, "")), http.StatusForbidden, "operation_not_allowed")
	e.assertError(g.send(g.writeRequest(e.serviceToken, company, http.MethodPost, "/pedidos", key, body)), http.StatusForbidden, "operation_not_allowed")
	e.assertError(create(company, ""), http.StatusBadRequest, "invalid_request")
	order := decodeOrderCreation(t, create(company, key))
	replayed := decodeOrderCreation(t, create(company, key))
	if replayed.ID != order.ID || len(e.olist.writesOf(company)) != 1 || len(e.olist.writesOf(otherCompany)) != 0 {
		t.Fatal("the write grant did not stay scoped, or the replay sent a second write")
	}

	const deniedKey = "dashboard-denied-fixture"
	waitForDenial := e.listenForChange(`AFTER INSERT ON access_log
 FOR EACH ROW WHEN (NEW.status = 403 AND NEW.attempts > 0)`)
	e.olist.script(company, fault{status: http.StatusForbidden})
	denial := create(company, deniedKey)
	if denial.status != http.StatusForbidden || denial.body != `{"mensagem":"`+privateData+`"}`+"\n" {
		t.Fatalf("mirror changed the Olist 403: %d %s", denial.status, denial.body)
	}
	if replay := create(company, deniedKey); replay.status != denial.status || replay.body != denial.body {
		t.Fatalf("the replay changed the Olist 403: %d %s", replay.status, replay.body)
	}
	if len(e.olist.writesOf(company)) != 2 {
		t.Fatal("the Gateway resent a denied write")
	}
	waitForDenial()
	denials, err := e.store.OlistDenials(t.Context(), company)
	if err != nil {
		t.Fatal(err)
	}
	when, denied := denials[createOrder]
	if !denied {
		t.Fatal("the Olist denial was not logged")
	}
	stamp := when.UTC().Format(time.DateOnly)
	const notice = "Olist denied this operation for"
	page(http.MethodGet, path+"/permissions?account="+company, nil, http.StatusOK, notice, stamp,
		`name="level.orders" value="orders.insert_edit" checked`)
	page(http.MethodGet, path, nil, http.StatusOK, "Olist denied “Criar pedido” for", stamp)
	otherEditor := page(http.MethodGet, path+"/permissions?account="+otherCompany, nil, http.StatusOK)
	if strings.Contains(otherEditor, notice) {
		t.Fatal("the 403 notice appeared on another account")
	}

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

// TestDashboardBulkGrant grants every read to two accounts with one button and
// saves it without a confirmation. No write comes with it.
func TestDashboardBulkGrant(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	const first, second = "empresa_01", "empresa_02"
	g.authorize(first, second)
	_, session := e.operator()
	created, err := e.creds.Create(t.Context(), admin.Actor{}, "Fictional reader")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, created.Token)
	post := func(form url.Values, status int) string {
		t.Helper()
		form.Set("csrf", admin.SessionCSRF(session))
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, g.callback+"/credentials/"+created.Credential.ID+"/permissions", strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "gateway_session", Value: session})
		res, err := client.Transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != status {
			t.Fatalf("save status %d, want %d", res.StatusCode, status)
		}
		return string(body)
	}
	shown := post(url.Values{"account": {first, second}, "set": {"level:read"}}, http.StatusOK)
	form := url.Values{"account": {first, second}}
	for _, found := range regexp.MustCompile(`name="level\.[a-z_]+" value="([a-z_]+\.read)" checked`).FindAllStringSubmatch(shown, -1) {
		form.Set(admin.LevelField(catalog.ParseScope(found[1]).Module), found[1])
	}
	post(form, http.StatusSeeOther)
	stored, err := e.creds.Get(t.Context(), created.Credential.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := len(admin.EveryModule(admin.LevelRead))
	if want == 0 || len(stored.Grants) != 2*want {
		t.Fatalf("stored %d grants, want %d for each account", len(stored.Grants), want)
	}
	for _, grant := range stored.Grants {
		if grant.Level != catalog.Read {
			t.Fatalf("all reads granted %s", grant.Scope())
		}
	}
	e.assertData(g.getAs(created.Token, second, "/contas-receber"), second, "/contas-receber")
	e.assertError(g.send(g.writeRequest(created.Token, first, http.MethodPost, "/pedidos", "bulk-fixture", `{}`)), http.StatusForbidden, "operation_not_allowed")
}

// confirmToken reads the token of the confirmation that a page shows.
func confirmToken(t *testing.T, body string) string {
	t.Helper()
	found := regexp.MustCompile(`name="confirm" value="([a-f0-9]{64})"`).FindStringSubmatch(body)
	if found == nil {
		t.Fatal("no confirmation in the answer")
	}
	return found[1]
}
