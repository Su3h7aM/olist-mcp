//go:build integration

package integration

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// TestDashboardCredentialWorkflow manages a credential in the dashboard, uses
// it on the API and watches the use in the dashboard.
func TestDashboardCredentialWorkflow(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_REQUEST_TIMEOUT": "200ms", "GATEWAY_MCP_ORIGIN": mcpTestOrigin})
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
	page(http.MethodPost, path+"/permissions", url.Values{
		"account": {company}, "op": {receivables, "ObterContaReceberAction", createOrder},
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

	page(http.MethodPost, path+"/permissions", url.Values{"account": {otherCompany}, "op": {receivables}}, http.StatusSeeOther)
	listing := parseMCP(t, sendMCP(t, g, token, "tools/list", "", `{}`))
	listedWrite := false
	for _, tool := range listing.Tools {
		switch tool.Name {
		case "create_order":
			listedWrite = !tool.Annotations.ReadOnlyHint
		case "delete_quote":
			t.Fatal("MCP listed an ungranted write tool")
		}
	}
	if !listedWrite {
		t.Fatal("the dashboard grant did not list create_order as a write tool")
	}
	const key, body = "dashboard-order-fixture", `{}`
	create := func(account, key string) response {
		return g.send(g.writeRequest(token, account, http.MethodPost, "/pedidos", key, body))
	}
	callCreate := func(account, key string) response {
		args := fmt.Sprintf(`{"account":%q,"idempotency_key":%q,"body":%s}`, account, key, body)
		return sendMCP(t, g, token, "tools/call", "create_order", args)
	}
	e.assertError(create(otherCompany, key), http.StatusForbidden, "operation_not_allowed")
	if !parseMCP(t, callCreate(otherCompany, key)).IsError {
		t.Fatal("the write grant escaped to another account")
	}
	ungranted := sendMCP(t, g, token, "tools/call", "delete_quote", fmt.Sprintf(`{"account":%q,"idempotency_key":%q,"id":1}`, company, key))
	if !parseMCP(t, ungranted).IsError {
		t.Fatal("MCP called an ungranted write tool")
	}
	e.assertError(g.send(g.writeRequest(token, company, http.MethodDelete, "/orcamentos/1", key, "")), http.StatusForbidden, "operation_not_allowed")
	e.assertError(g.send(g.writeRequest(e.serviceToken, company, http.MethodPost, "/pedidos", key, body)), http.StatusForbidden, "operation_not_allowed")
	e.assertError(create(company, ""), http.StatusBadRequest, "invalid_request")
	order := decodeOrderCreation(t, create(company, key))
	replayed := checkMCPWrite(t, callCreate(company, key), company, http.StatusOK, "")
	if replayed.ID != order.ID || len(e.olist.writesOf(company)) != 1 || len(e.olist.writesOf(otherCompany)) != 0 {
		t.Fatal("the write grant did not stay scoped, or the replay sent a second write")
	}

	const deniedKey = "dashboard-denied-fixture"
	e.olist.script(company, fault{status: http.StatusForbidden})
	denial := create(company, deniedKey)
	if denial.status != http.StatusForbidden || denial.body != `{"mensagem":"`+privateData+`"}`+"\n" {
		t.Fatalf("mirror changed the Olist 403: %d %s", denial.status, denial.body)
	}
	mcpDenial := callCreate(company, deniedKey)
	checkMCPWrite(t, mcpDenial, company, http.StatusForbidden, "permission_denied")
	if !strings.Contains(mcpDenial.body, "check the application permissions in Olist") {
		t.Fatal("the MCP 403 lacked recovery steps")
	}
	e.assertNoSecretsIn("the MCP 403", mcpDenial.body)
	if len(e.olist.writesOf(company)) != 2 {
		t.Fatal("the MCP resent a denied write")
	}
	stamp := waitForOlistDenial(t, e, company, createOrder)
	const notice = "Olist denied this operation on"
	page(http.MethodGet, path+"/permissions?account="+company, nil, http.StatusOK, notice, stamp,
		`name="op" value="CriarPedidoAction" checked`)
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

func TestDashboardPermissionSaveKeepsUnseenFixedFilters(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	const first, second, operation = "empresa_01", "empresa_02", "ListarContasReceberAction"
	const parameter = "situacao"
	g.authorize(first, second)
	_, session := e.operator()
	ctx := t.Context()
	created, err := e.creds.Create(ctx, admin.Actor{}, "Fictional filter partner")
	if err != nil {
		t.Fatal(err)
	}
	id := created.Credential.ID
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, id, []string{first, second}, []storage.OperationGrant{
		{AccountSlug: first, OperationID: operation},
		{AccountSlug: second, OperationID: operation, FixedFilters: map[string][]string{parameter: {"atrasadas"}}},
	}); err != nil {
		t.Fatal(err)
	}
	request := func(method, query string, form url.Values) (int, string) {
		t.Helper()
		if form != nil {
			form.Set("csrf", admin.SessionCSRF(session))
		}
		req, err := http.NewRequestWithContext(ctx, method, g.callback+"/credentials/"+id+"/permissions"+query, strings.NewReader(form.Encode()))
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
		return res.StatusCode, string(body)
	}
	if status, body := request(http.MethodGet, "?account="+first, nil); status != http.StatusOK || strings.Contains(body, `value="atrasadas" selected`) {
		t.Fatal("the first editor must not load the second account's filter")
	}
	field := admin.FilterField(operation, parameter)
	audit := func(want ...string) int {
		t.Helper()
		var count int
		var changed []storage.FixedFilterChange
		if err := e.pool.QueryRow(ctx, `SELECT count(*) OVER (), fixed_filters_changed FROM admin_audit
			WHERE target = $1 AND action = 'credential.permissions' ORDER BY id DESC LIMIT 1`, id).Scan(&count, &changed); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, filter := range changed {
			if filter.Account != second || filter.Operation != operation {
				t.Fatalf("unexpected audit filter: %+v", filter)
			}
			names = append(names, filter.Parameter)
		}
		if !slices.Equal(names, want) {
			t.Fatalf("audit filters = %v, want %v", names, want)
		}
		return count
	}
	initialAudit := audit(parameter)
	status, body := request(http.MethodPost, "", url.Values{
		"edit": {first}, "account": {first, second}, "op": {operation}, field: {""},
	})
	assertFilters := func(want map[string][]string) {
		t.Helper()
		stored, err := e.creds.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(stored.Operations) != 2 || len(stored.Operations[0].FixedFilters) != 0 || !maps.EqualFunc(stored.Operations[1].FixedFilters, want, slices.Equal) {
			t.Fatalf("save status %d, stored grants %+v: want unfiltered first account and second account filters %v", status, stored.Operations, want)
		}
	}
	assertFilters(map[string][]string{parameter: {"atrasadas"}})
	assertRejected := func(status int, body string) {
		t.Helper()
		if status != http.StatusBadRequest || !strings.Contains(body, `role="alert"`) || !strings.Contains(body, "Open the account separately") {
			t.Fatalf("save status %d, want an inline form error with a recovery step", status)
		}
	}
	assertRejected(status, body)
	if count := audit(parameter); count != initialAudit {
		t.Fatalf("rejected save wrote an audit row: %d, want %d", count, initialAudit)
	}

	// A form for the second account can change a filter that it loaded.
	reviewField := "reviewed." + field
	revision := regexp.MustCompile(`name="` + regexp.QuoteMeta(reviewField) + `" value="([a-f0-9]+)"`)
	openSecond := func(value string) url.Values {
		t.Helper()
		status, body := request(http.MethodGet, "?account="+second, nil)
		match := revision.FindStringSubmatch(body)
		if status != http.StatusOK || !strings.Contains(body, `value="`+value+`" selected`) || match == nil {
			t.Fatalf("second editor status %d, want the stored %q filter and its revision", status, value)
		}
		return url.Values{"edit": {second}, "account": {second}, "op": {operation}, field: {value}, reviewField: {match[1]}}
	}
	stale := openSecond("atrasadas")
	fresh := openSecond("atrasadas")
	fresh.Set(field, "pago")
	if status, _ := request(http.MethodPost, "", fresh); status != http.StatusSeeOther {
		t.Fatalf("reviewed filter change = %d", status)
	}
	assertFilters(map[string][]string{parameter: {"pago"}})

	stale.Set(field, "")
	status, body = request(http.MethodPost, "", stale)
	assertRejected(status, body)
	match := revision.FindStringSubmatch(body)
	if match == nil || match[1] != stale.Get(reviewField) {
		t.Fatal("the rejected form did not keep the original revision")
	}
	assertRejected(request(http.MethodPost, "", stale))
	assertFilters(map[string][]string{parameter: {"pago"}})
	if count := audit(parameter); count != initialAudit+1 {
		t.Fatalf("stale saves wrote audit rows: %d, want %d", count, initialAudit+1)
	}

	fresh = openSecond("pago")
	fresh.Del(field)
	assertRejected(request(http.MethodPost, "", fresh))
	assertFilters(map[string][]string{parameter: {"pago"}})
	const added = "idVenda"
	fresh.Set(field, "")
	fresh.Set(admin.FilterField(operation, added), "42")
	if status, _ := request(http.MethodPost, "", fresh); status != http.StatusSeeOther {
		t.Fatalf("reviewed filter removal = %d", status)
	}
	assertFilters(map[string][]string{added: {"42"}})
	if count := audit(added, parameter); count != initialAudit+2 {
		t.Fatalf("audit row count = %d, want %d", count, initialAudit+2)
	}
}

func waitForOlistDenial(t *testing.T, e *env, account, operation string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		denials, err := e.store.OlistDenials(ctx, account)
		if err != nil {
			t.Fatal(err)
		}
		if when, found := denials[operation]; found {
			return when.UTC().Format(time.DateOnly)
		}
		select {
		case <-ctx.Done():
			t.Fatal("the Olist denial was not logged")
		case <-tick.C:
		}
	}
}
