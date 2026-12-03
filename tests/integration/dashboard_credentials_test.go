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
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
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
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, id, []string{first, second}, []storage.ModuleGrant{
		{AccountSlug: first, Module: "receivables", Level: catalog.Read},
		{AccountSlug: second, Module: "receivables", Level: catalog.Read, FixedFilters: map[string]map[string][]string{operation: {parameter: {"atrasadas"}}}},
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
	// ask posts a form that must wait for the operator and returns the answer.
	ask := func(form url.Values, fragments ...string) string {
		t.Helper()
		status, body := request(http.MethodPost, "", form)
		if status != http.StatusOK {
			t.Fatalf("save status %d, want a confirmation", status)
		}
		for _, fragment := range append(fragments, "Nothing is saved yet.") {
			if !strings.Contains(body, fragment) {
				t.Errorf("confirmation: missing %q", fragment)
			}
		}
		return confirmToken(t, body)
	}
	confirm := func(form url.Values, token string) {
		t.Helper()
		confirmed := maps.Clone(form)
		confirmed.Set("confirm", token)
		if status, _ := request(http.MethodPost, "", confirmed); status != http.StatusSeeOther {
			t.Fatalf("confirmed save = %d", status)
		}
	}
	assertFilters := func(want map[string][]string) {
		t.Helper()
		stored, err := e.creds.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if len(stored.Grants) != 2 || len(stored.Grants[0].FixedFilters) != 0 || !maps.EqualFunc(stored.Grants[1].FixedFilters[operation], want, slices.Equal) {
			t.Fatalf("stored grants %+v: want unfiltered first account and second account filters %v", stored.Grants, want)
		}
	}
	// A save that would drop the filter of an account that the editor did not
	// load changes nothing until the operator confirms it.
	ask(url.Values{"edit": {first}, "account": {first, second}, "level.receivables": {"receivables.read"}, field: {""}},
		"Replaces the stored access", "Removes a fixed filter", "situacao=atrasadas")
	assertFilters(map[string][]string{parameter: {"atrasadas"}})
	if count := audit(parameter); count != initialAudit {
		t.Fatalf("an unconfirmed save wrote an audit row: %d, want %d", count, initialAudit)
	}

	// A change of a filter that the editor loaded waits too.
	const reviewField = "reviewed"
	revision := regexp.MustCompile(`name="` + reviewField + `" value="([a-f0-9]+)"`)
	openSecond := func(value string) url.Values {
		t.Helper()
		status, body := request(http.MethodGet, "?account="+second, nil)
		var revisions []string
		for _, match := range revision.FindAllStringSubmatch(body, -1) {
			revisions = append(revisions, match[1])
		}
		if status != http.StatusOK || !strings.Contains(body, `value="`+value+`" selected`) || len(revisions) != 2 {
			t.Fatalf("second editor status %d, want the stored %q filter and the revisions of it and of the levels", status, value)
		}
		return url.Values{"edit": {second}, "account": {second}, "level.receivables": {"receivables.read"}, field: {value}, reviewField: revisions}
	}
	stale := openSecond("atrasadas")
	fresh := openSecond("atrasadas")
	fresh.Set(field, "pago")
	token := ask(fresh, "Changes a fixed filter", "situacao=atrasadas", "situacao=pago")
	assertFilters(map[string][]string{parameter: {"atrasadas"}})
	confirm(fresh, token)
	assertFilters(map[string][]string{parameter: {"pago"}})

	// A confirmation holds for the filters that it showed: after another save,
	// it shows the stored ones again.
	stale.Set(field, "")
	staleToken := ask(stale, "Removes a fixed filter", "situacao=pago")
	fresh = openSecond("pago")
	fresh.Set(field, "aberto")
	confirm(fresh, ask(fresh, "Changes a fixed filter"))
	stale.Set("confirm", staleToken)
	ask(stale, "Removes a fixed filter", "situacao=aberto")
	assertFilters(map[string][]string{parameter: {"aberto"}})
	if count := audit(parameter); count != initialAudit+2 {
		t.Fatalf("stale saves wrote audit rows: %d, want %d", count, initialAudit+2)
	}

	fresh = openSecond("aberto")
	fresh.Del(field)
	ask(fresh, "Removes a fixed filter")
	assertFilters(map[string][]string{parameter: {"aberto"}})
	const added = "idVenda"
	fresh.Set(field, "")
	fresh.Set(admin.FilterField(operation, added), "42")
	confirm(fresh, ask(fresh, "Removes a fixed filter", "Adds a fixed filter"))
	assertFilters(map[string][]string{added: {"42"}})
	if count := audit(added, parameter); count != initialAudit+3 {
		t.Fatalf("audit row count = %d, want %d", count, initialAudit+3)
	}

	// Another administrator lowers a level that no filter guards. The editor
	// that loaded the higher level cannot restore it without a confirmation.
	levels := func(level catalog.Capability) []storage.ModuleGrant {
		return []storage.ModuleGrant{{Module: "receivables", Level: level}}
	}
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, id, []string{first}, levels(catalog.InsertEdit)); err != nil {
		t.Fatal(err)
	}
	status, body := request(http.MethodGet, "?account="+first, nil)
	loaded := revision.FindStringSubmatch(body)
	if status != http.StatusOK || loaded == nil {
		t.Fatalf("first editor status %d, want the revision of the levels", status)
	}
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, id, []string{first}, levels(catalog.Read)); err != nil {
		t.Fatal(err)
	}
	restore := url.Values{"edit": {first}, "account": {first}, "level.receivables": {"receivables.insert_edit"}, reviewField: {loaded[1]}}
	token = ask(restore, "Replaces the stored access")
	if stored, err := e.creds.Get(ctx, id); err != nil || len(stored.Grants) != 1 || stored.Grants[0].Level != catalog.Read {
		t.Fatalf("a stale save changed the lowered level: %+v, %v", stored.Grants, err)
	}
	confirm(restore, token)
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
