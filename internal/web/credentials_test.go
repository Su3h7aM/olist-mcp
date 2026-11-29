package web

import (
	"context"
	"crypto/sha256"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const (
	listReceivables = "ListarContasReceberAction"
	receivablesRead = "receivables:read"
)

// credentialStore is a fake of the credential persistence that records the
// last change.
type credentialStore struct {
	list    []storage.Credential
	changes []string
	granted []storage.ModuleGrant
	rate    *int
}

func (s *credentialStore) CreateCredential(_ context.Context, name, prefix string, _ [sha256.Size]byte, event storage.AuditEvent) (storage.Credential, error) {
	s.changes = append(s.changes, event.Action)
	created := storage.Credential{ID: "new-id", Name: name, TokenPrefix: prefix, Status: storage.CredentialStatusActive}
	s.list = append(s.list, created)
	return created, nil
}

func (s *credentialStore) GetCredential(_ context.Context, id string) (storage.Credential, error) {
	if credential, ok := findCredential(s.list, id); ok {
		return credential, nil
	}
	return storage.Credential{}, storage.ErrNotFound
}

func (s *credentialStore) ListCredentials(context.Context) ([]storage.Credential, error) {
	return s.list, nil
}

func (s *credentialStore) change(id string, event storage.AuditEvent) error {
	credential, ok := findCredential(s.list, id)
	switch {
	case !ok:
		return storage.ErrNotFound
	case revoked(credential):
		return storage.ErrCredentialRevoked
	}
	s.changes = append(s.changes, event.Action)
	return nil
}

func (s *credentialStore) RevokeCredential(_ context.Context, id string, event storage.AuditEvent) error {
	return s.change(id, event)
}

func (s *credentialStore) SetCredentialPermissions(_ context.Context, id string, _ []string, _ []storage.ModuleGrant, event storage.AuditEvent) error {
	return s.change(id, event)
}

func (s *credentialStore) SetCredentialAccountPermissions(_ context.Context, id string, _ []string, grants []storage.ModuleGrant, _ []string, event storage.AuditEvent) error {
	s.granted = grants
	return s.change(id, event)
}

func (s *credentialStore) RemoveCredentialAccount(_ context.Context, id, slug string, event storage.AuditEvent) error {
	if credential, ok := findCredential(s.list, id); ok && !slices.Contains(credential.Accounts, slug) {
		return storage.ErrNotFound
	}
	return s.change(id, event)
}

func (s *credentialStore) SetCredentialRate(_ context.Context, id string, rate *int, event storage.AuditEvent) error {
	s.rate = rate
	return s.change(id, event)
}

type credentialsFixture struct {
	t       *testing.T
	handler http.Handler
	store   *credentialStore
	session *http.Cookie
	csrf    string
}

func newCredentialsFixture(t *testing.T) credentialsFixture {
	t.Helper()
	base, users := testUsers(t)
	accountStore := &securityAccountStore{loginStore: base, list: []storage.AccountSummary{
		summary("north", "North Store", accounts.StatusActive),
		summary("south", "South Store", accounts.StatusDisabled),
	}}
	rate := 30
	revokedAt := time.Now().Add(-time.Hour)
	store := &credentialStore{list: []storage.Credential{
		{ID: "partner", Name: "Collection partner", TokenPrefix: "olgw_partner1", Status: storage.CredentialStatusActive, RatePerMinute: &rate, Accounts: []string{"north"}, CreatedAt: time.Now().Add(-48 * time.Hour), Grants: grants([]string{"north"}, []string{receivablesRead}, true)},
		{ID: "empty", Name: "Agent", TokenPrefix: "olgw_agent001", Status: storage.CredentialStatusActive},
		{ID: "old", Name: "Old integration", TokenPrefix: "olgw_old00001", Status: storage.CredentialStatusRevoked, RevokedAt: &revokedAt},
	}}
	handler := New(Options{Base: "/operator", Secure: true, Users: users, Accounts: admin.NewAccounts(accountStore, nil), Credentials: admin.NewCredentials(store)})
	session, csrf := signInSession(t, handler, "/operator")
	return credentialsFixture{t, handler, store, session, csrf}
}

func (f credentialsFixture) get(path string, status int) string {
	f.t.Helper()
	res := sendForm(f.handler, http.MethodGet, "/operator"+path, nil, f.session)
	if res.Code != status {
		f.t.Fatalf("GET %s = %d, want %d", path, res.Code, status)
	}
	return res.Body.String()
}

func (f credentialsFixture) post(path string, values url.Values) (int, string, string) {
	if values == nil {
		values = url.Values{}
	}
	values.Set("csrf", f.csrf)
	res := sendForm(f.handler, http.MethodPost, "/operator"+path, values, f.session)
	return res.Code, res.Header().Get("Location"), res.Body.String()
}

func mustNotContain(t *testing.T, what, body string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if strings.Contains(body, fragment) {
			t.Errorf("%s: shows %q", what, fragment)
		}
	}
}

func TestCredentialsHomeAndPages(t *testing.T) {
	f := newCredentialsFixture(t)
	detail := func(id string) string { return openRow(t, f.handler, "/credentials/"+id, f.session) }
	body := detail("partner")
	mustContain(t, "granted credential", body,
		"Collection partner", "olgw_partner1…", "North Store", "Listar contas a receber", "situacao=atrasadas",
		"A fixed filter does not limit every route", "Obter conta a receber", `value="30"`,
		"Revoke Collection partner?", "/permissions?account=north", `href="/operator/credentials/partner/permissions"`,
		"Active")

	body = detail("empty")
	mustContain(t, "credential without access", body, "No access. This credential cannot read any account.", "Add access")
	mustNotContain(t, "credential without access", body, "does not limit")

	body = detail("old")
	mustContain(t, "revoked credential", body, "no longer works")
	mustNotContain(t, "revoked credential", body, "Add access", "Revoke Old integration?", "Requests per minute")

	f.get("/credentials/missing", http.StatusNotFound)
	body = f.get("/credentials/add", http.StatusOK)
	mustContain(t, "add page", body, `href="/operator/credentials"`, `name="name"`, "required", "novalidate")

	f.store.list = nil
	res := sendForm(f.handler, http.MethodGet, "/operator/credentials", nil, f.session)
	if res.Header().Get("Location") != "/operator/credentials/add" {
		t.Fatalf("home without credentials goes to %q", res.Header().Get("Location"))
	}
}

func TestCredentialShowsMigrationLosses(t *testing.T) {
	f := newCredentialsFixture(t)
	f.store.list[0].MigrationLosses = []storage.GrantMigrationLoss{{
		Account: "north", Operation: listReceivables, Module: "receivables", Capability: "read", Reason: "incomplete_scope",
	}}
	body := openRow(t, f.handler, "/credentials/partner", f.session)
	mustContain(t, "migration report", body, "Access removed when permissions moved to modules",
		"North Store · Receivables · Read · Listar contas a receber", "held only part of the module capability")
}

func TestCreateCredentialShowsTokenOnce(t *testing.T) {
	f := newCredentialsFixture(t)
	code, _, body := f.post("/credentials", url.Values{"name": {"  "}})
	if code != http.StatusBadRequest || len(f.store.changes) != 0 {
		t.Fatalf("empty name = %d, changes %v", code, f.store.changes)
	}
	mustContain(t, "rejected add", body, ">"+admin.MissingCredentialName+"</p>", `aria-invalid="true"`)

	code, _, body = f.post("/credentials", url.Values{"name": {"Reporting"}})
	if code != http.StatusOK {
		t.Fatalf("create = %d", code)
	}
	mustContain(t, "token panel", body, "Reporting created", "It is not shown again.", `id="new-token"`, `data-copy="new-token"`, ">olgw_", `href="/operator/credentials/new-id"`)
	start := strings.Index(body, ">olgw_") + 1
	token := body[start : start+strings.IndexByte(body[start:], '<')]
	if len(token) < 40 {
		t.Fatalf("token = %q", token)
	}
	if page := f.get("/credentials/new-id", http.StatusOK); strings.Contains(page, token) {
		t.Fatal("the credential page shows the token again")
	}
	if !slices.Equal(f.store.changes, []string{"credential.create"}) {
		t.Fatalf("changes = %v", f.store.changes)
	}
}

func TestCredentialRateAndRevoke(t *testing.T) {
	f := newCredentialsFixture(t)
	code, _, body := f.post("/credentials/partner/rate", url.Values{"rate": {"zero"}})
	if code != http.StatusBadRequest || len(f.store.changes) != 0 {
		t.Fatalf("bad rate = %d", code)
	}
	mustContain(t, "bad rate", body, ">"+admin.RateRule+"</p>", `value="zero"`)
	code, location, _ := f.post("/credentials/partner/rate", url.Values{"rate": {""}})
	if code != http.StatusSeeOther || location != "/operator/credentials/partner" || f.store.rate != nil {
		t.Fatalf("clear rate = %d %q %v", code, location, f.store.rate)
	}
	code, location, _ = f.post("/credentials/partner/revoke", nil)
	if code != http.StatusSeeOther || location != "/operator/credentials/partner" {
		t.Fatalf("revoke = %d %q", code, location)
	}
	// A revoked credential refuses changes and says why.
	res := sendForm(f.handler, http.MethodPost, "/operator/credentials/old/rate", url.Values{"csrf": {f.csrf}, "rate": {"4"}}, f.session)
	note := cookieNamed(res.Result(), "gateway_notice")
	if res.Code != http.StatusSeeOther || note == nil {
		t.Fatalf("rate of a revoked credential = %d", res.Code)
	}
	page := sendForm(f.handler, http.MethodGet, "/operator/credentials/old", nil, f.session, note)
	mustContain(t, "revoked notice", page.Body.String(), "is revoked, so it cannot change.")
	if !slices.Equal(f.store.changes, []string{"credential.rate", "credential.revoke"}) {
		t.Fatalf("changes = %v", f.store.changes)
	}
	if code, location, _ = f.post("/credentials/missing/revoke", nil); code != http.StatusSeeOther || location != "/operator/credentials" {
		t.Fatalf("revoke of an unknown credential = %d %q", code, location)
	}
}

func TestPermissionEditor(t *testing.T) {
	f := newCredentialsFixture(t)
	body := f.get("/credentials/partner/permissions?account=north", http.StatusOK)
	mustContain(t, "edit access", body,
		"Edit access to North Store", `name="edit" value="north"`,
		`name="account" value="north" checked`, `name="scope" value="`+receivablesRead+`" checked`,
		`<option value="atrasadas" selected`, `name="reviewed" value="`, "On 1 account:", "1 module with read access", "1 fixed filter",
		"A fixed filter does not limit every route", "Remove access to North Store?", "not available")
	mustContain(t, "write operations", body, "This route is not available", "Criar conta a receber", `name="scope" value="orders:insert_edit"`, `name="scope" value="quotes:delete"`, "Delete")
	mustNotContain(t, "supported write operations", body, `name="scope" value="orders:insert_edit" disabled`, `name="scope" value="orders:insert_edit" checked`, `name="scope" value="quotes:delete" disabled`, `name="scope" value="quotes:delete" checked`)
	mustNotContain(t, "unsupported operation", body, `value="receivables:insert_edit"`, `value="receivables:delete"`, `value="deposits:insert_edit"`, `value="deposits:delete"`)
	if strings.Contains(body, `name="f.CriarContaReceberAction.`) {
		t.Error("a write operation offers filters")
	}

	body = f.get("/credentials/empty/permissions", http.StatusOK)
	mustContain(t, "new access", body, ">Add access", "No account selected", "No module capability selected")
	mustNotContain(t, "new access", body, `" checked`, "Remove access to", `name="edit"`, `name="copy"`)

	// An account that is not granted starts an empty form.
	body = f.get("/credentials/partner/permissions?account=south", http.StatusOK)
	mustNotContain(t, "ungranted account", body, `" checked`, "Remove access to")

	f.get("/credentials/missing/permissions", http.StatusNotFound)
	res := sendForm(f.handler, http.MethodGet, "/operator/credentials/old/permissions", nil, f.session)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/operator/credentials/old" {
		t.Fatalf("editor of a revoked credential = %d", res.Code)
	}
}

// A stored filter on a parameter that the catalog no longer lists stays in
// the form and blocks the save: dropping it would widen the access.
func TestPermissionEditorKeepsUnknownFilters(t *testing.T) {
	f := newCredentialsFixture(t)
	f.store.list[0].Grants[0].FixedFilters[listReceivables] = map[string][]string{"gone": {"x"}}
	field := admin.FilterField(listReceivables, "gone")
	body := f.get("/credentials/partner/permissions?account=north", http.StatusOK)
	mustContain(t, "unknown filter", body, `name="`+field+`"`, `value="x"`, admin.UnknownFilter, "More filters")
	code, _, body := f.post("/credentials/partner/permissions", url.Values{"account": {"north"}, "scope": {receivablesRead}, field: {"x"}})
	if code != http.StatusBadRequest || len(f.store.changes) != 0 {
		t.Fatalf("save with an unknown filter = %d, changes %v", code, f.store.changes)
	}
	mustContain(t, "rejected unknown filter", body, `name="`+field+`"`, admin.UnknownFilter)
}

func TestSavePermissions(t *testing.T) {
	f := newCredentialsFixture(t)
	field := admin.FilterField(listReceivables, "idVenda")
	tags := admin.FilterField(listReceivables, "marcadores")
	form := url.Values{"account": {"north", "south"}, "scope": {receivablesRead}, field: {"abc"}, tags: {"vip, late"}}
	code, _, body := f.post("/credentials/partner/permissions", form)
	if code != http.StatusBadRequest || len(f.store.changes) != 0 {
		t.Fatalf("bad filter = %d, changes %v", code, f.store.changes)
	}
	mustContain(t, "bad filter", body, "data-dirty", "Enter a whole number.", `value="abc"`, `value="vip, late"`, `name="account" value="south" checked`)

	for name, tc := range map[string]struct {
		form    url.Values
		message string
	}{
		"no account":             {url.Values{"scope": {receivablesRead}}, "Choose at least one account."},
		"no operation":           {url.Values{"account": {"north"}}, "Choose at least one module capability."},
		"unsupported write":      {url.Values{"account": {"north"}, "scope": {"receivables:insert_edit"}}, "module capability is unavailable"},
		"filter of no operation": {url.Values{"account": {"north"}, "scope": {"orders:read"}, tags: {"vip"}}, "Select the module capability"},
		"unknown enum":           {url.Values{"account": {"north"}, "scope": {receivablesRead}, admin.FilterField(listReceivables, "situacao"): {"late"}}, "Choose one of the listed values."},
	} {
		code, _, body := f.post("/credentials/partner/permissions", tc.form)
		if code != http.StatusBadRequest {
			t.Errorf("%s = %d", name, code)
		}
		mustContain(t, name, body, tc.message)
	}
	if len(f.store.changes) != 0 {
		t.Fatalf("invalid forms changed the store: %v", f.store.changes)
	}

	form.Set(field, "")
	// The form did not load the access of north, so the save waits.
	code, _, body = f.post("/credentials/partner/permissions", form)
	if code != http.StatusOK || len(f.store.changes) != 0 {
		t.Fatalf("replacing save = %d, changes %v", code, f.store.changes)
	}
	form.Set("confirm", confirmToken(t, body))
	code, location, _ := f.post("/credentials/partner/permissions", form)
	if code != http.StatusSeeOther || location != "/operator/credentials/partner" || len(f.store.granted) != 2 {
		t.Fatalf("save = %d %q %+v", code, location, f.store.granted)
	}
	if got := f.store.granted[0].FixedFilters[listReceivables]["marcadores"]; !slices.Equal(got, []string{"vip", "late"}) {
		t.Fatalf("list filter = %q", got)
	}

	// Datastar gets the form again with the error, or the next page.
	send := func(values url.Values) string {
		values.Set("csrf", f.csrf)
		req := newFormRequest(http.MethodPost, "/operator/credentials/partner/permissions", values, f.session)
		req.Header.Set("Datastar-Request", "true")
		return serve(f.handler, req).Body.String()
	}
	mustContain(t, "datastar rejection", send(url.Values{"scope": {receivablesRead}}), "datastar-patch-elements", `id="permissions-form"`, "Choose at least one account.")
	mustContain(t, "datastar save", send(url.Values{"edit": {"north"}, "account": {"north"}, "scope": {receivablesRead}, admin.FilterField(listReceivables, "situacao"): {"atrasadas"}}), "datastar-patch-signals", `"goto":"/operator/credentials/partner"`)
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

func TestSavePermissionsAsksBeforeASensitiveChange(t *testing.T) {
	f := newCredentialsFixture(t)
	// A new write and delete, and the stored filter goes away.
	form := url.Values{"edit": {"north"}, "account": {"north"}, "scope": {receivablesRead, "orders:insert_edit", "quotes:delete"}}
	code, _, body := f.post("/credentials/partner/permissions", form)
	if code != http.StatusOK || len(f.store.changes) != 0 {
		t.Fatalf("sensitive save = %d, changes %v", code, f.store.changes)
	}
	mustContain(t, "confirmation", body,
		"Let Collection partner change data in Olist?", "North Store", "Adds 1 module with insert/edit access", "Criar pedido", "Adds 1 module with delete access", "Excluir orçamento",
		"Removes a fixed filter", "situacao=atrasadas", "can then read the records that this filter hides", `name="scope" value="orders:insert_edit" checked`)
	mustNotContain(t, "confirmation", body, "Replaces the stored access")
	if strings.Index(body, "Adds 1 module with delete access") > strings.Index(body, "Adds 1 module with insert/edit access") {
		t.Error("the confirmation does not show the delete first")
	}
	token := confirmToken(t, body)

	// Cancel shows the form again and saves nothing.
	form.Set("set", "cancel")
	code, _, body = f.post("/credentials/partner/permissions", form)
	if code != http.StatusOK || len(f.store.changes) != 0 || strings.Contains(body, `name="confirm"`) {
		t.Fatalf("cancel = %d, changes %v", code, f.store.changes)
	}
	form.Del("set")

	form.Set("csrf", f.csrf)
	req := newFormRequest(http.MethodPost, "/operator/credentials/partner/permissions", form, f.session)
	req.Header.Set("Datastar-Request", "true")
	mustContain(t, "datastar confirmation", serve(f.handler, req).Body.String(), "datastar-patch-elements", `id="permissions-confirm"`, `value="`+token+`"`)

	// The token confirms this draft only.
	other := maps.Clone(form)
	other["scope"] = []string{"orders:insert_edit"}
	other.Set("confirm", token)
	if code, _, body = f.post("/credentials/partner/permissions", other); code != http.StatusOK || len(f.store.changes) != 0 {
		t.Fatalf("a token confirmed another draft: %d %v", code, f.store.changes)
	}
	mustContain(t, "new confirmation", body, "Removes 1 module with read access")

	form.Set("confirm", token)
	code, location, _ := f.post("/credentials/partner/permissions", form)
	if code != http.StatusSeeOther || location != "/operator/credentials/partner" || len(f.store.granted) != 3 {
		t.Fatalf("confirmed save = %d %q %+v", code, location, f.store.granted)
	}
}

// datastar posts the form as a button or a change of the editor does and
// returns the patches.
func (f credentialsFixture) datastar(path string, values url.Values) string {
	f.t.Helper()
	values.Set("csrf", f.csrf)
	req := newFormRequest(http.MethodPost, "/operator"+path, values, f.session)
	req.Header.Set("Datastar-Request", "true")
	res := serve(f.handler, req)
	if res.Code != http.StatusOK {
		f.t.Fatalf("POST %s = %d", path, res.Code)
	}
	return res.Body.String()
}

// grantable counts the operations of the catalog that can be granted at a
// level.
func grantable(level admin.Level) int {
	var n int
	for _, resource := range admin.Resources() {
		if len(resource.Grantable(level)) > 0 {
			n++
		}
	}
	return n
}

// checkedOperations reads the operations that the checkboxes of a page or a
// patch hold.
func checkedOperations(body string) map[admin.Level][]string {
	checked := map[admin.Level][]string{}
	for _, found := range regexp.MustCompile(`name="scope" value="([a-z_:]+)" checked`).FindAllStringSubmatch(body, -1) {
		scope := catalog.ParseScope(found[1])
		checked[scope.Capability] = append(checked[scope.Capability], scope.String())
	}
	return checked
}

func TestCheckPermissionsPreviewsWithoutSaving(t *testing.T) {
	f := newCredentialsFixture(t)
	const check = "/credentials/partner/permissions/check"
	body := f.datastar(check, url.Values{
		"account": {"north"}, "scope": {receivablesRead}, admin.FilterField(listReceivables, "situacao"): {"atrasadas"},
	})
	mustContain(t, "preview", body, `id="save-summary"`, "On 1 account:", "1 module with read access", "1 fixed filter", "A fixed filter does not limit every route", `id="status-reads"`)
	// A change by the operator replaces no control that holds a value.
	mustNotContain(t, "preview", body, `name="scope"`, `name="account"`, `id="permissions-form"`)
	if len(f.store.changes) != 0 {
		t.Fatalf("a preview changed the store: %v", f.store.changes)
	}
}

func TestBulkChoicesChangeTheFormWithoutSaving(t *testing.T) {
	f := newCredentialsFixture(t)
	const check = "/credentials/partner/permissions/check"
	reads, writes, deletes := grantable(admin.LevelRead), grantable(admin.LevelWrite), grantable(admin.LevelDelete)
	zone := func(mode admin.BulkMode, resource string, levels ...admin.Level) string {
		return admin.BulkChange{Mode: mode, Levels: levels, Resource: resource}.String()
	}
	// Each case posts the operations that the form holds with one button.
	press := func(choice string, held ...string) map[admin.Level][]string {
		t.Helper()
		return checkedOperations(f.datastar(check, url.Values{"account": {"north"}, "scope": held, "set": {choice}}))
	}
	for name, tc := range map[string]struct {
		choice                 string
		held                   []string
		reads, writes, deletes int
	}{
		"all reads":    {zone(admin.BulkSelect, "", admin.LevelRead), []string{"orders:insert_edit"}, reads, 1, 0},
		"all writes":   {zone(admin.BulkSelect, "", admin.LevelWrite), []string{receivablesRead}, 1, writes, 0},
		"all deletes":  {zone(admin.BulkSelect, "", admin.LevelDelete), nil, 0, 0, deletes},
		"no changes":   {zone(admin.BulkClear, "", admin.LevelWrite, admin.LevelDelete), []string{receivablesRead, "orders:insert_edit", "quotes:delete"}, 1, 0, 0},
		"one resource": {zone(admin.BulkToggle, "receivables", admin.LevelRead), nil, 1, 0, 0},
	} {
		got := press(tc.choice, tc.held...)
		if len(got[admin.LevelRead]) != tc.reads || len(got[admin.LevelWrite]) != tc.writes || len(got[admin.LevelDelete]) != tc.deletes {
			t.Errorf("%s: %d reads, %d writes, %d deletes", name, len(got[admin.LevelRead]), len(got[admin.LevelWrite]), len(got[admin.LevelDelete]))
		}
	}

	body := f.datastar(check, url.Values{"set": {"accounts"}})
	mustContain(t, "all accounts", body, `value="north" checked`, `value="south" checked`, "On 2 accounts:")

	// A copy replaces the whole form with the operations and filters of the
	// source, and keeps the chosen accounts.
	body = f.datastar(check+"?set=copy", url.Values{"copy": {"north"}, "account": {"south"}, "scope": {"orders:insert_edit"}})
	mustContain(t, "copy", body, `id="permissions-form"`, "data-dirty", `value="south" checked`, `<option value="atrasadas" selected`, "On 1 account:", "1 module with read access")
	mustNotContain(t, "copy", body, `value="orders:insert_edit" checked`, `value="north" checked`)

	// Without scripts the buttons send the form to the save, which only shows
	// it again.
	code, _, body := f.post("/credentials/partner/permissions", url.Values{"account": {"north"}, "set": {zone(admin.BulkSelect, "", admin.LevelRead)}})
	if code != http.StatusOK || len(checkedOperations(body)[admin.LevelRead]) != reads {
		t.Fatalf("bulk without scripts = %d", code)
	}
	mustContain(t, "bulk without scripts", body, "data-dirty", "<!doctype html>")
	if len(f.store.changes) != 0 {
		t.Fatalf("a bulk choice changed the store: %v", f.store.changes)
	}
}

// Enter in a field presses the first submit button of the form, which must
// save and change nothing else.
func TestEditorSavesOnEnter(t *testing.T) {
	f := newCredentialsFixture(t)
	body := f.get("/credentials/partner/permissions?account=north", http.StatusOK)
	form := body[strings.Index(body, `id="permissions-form"`):]
	first := regexp.MustCompile(`<button[^>]*type="submit"[^>]*>`).FindString(form)
	if first != `<button type="submit" hidden>` {
		t.Fatalf("first submit button = %q", first)
	}
}

// A denial by Olist shows for the selected accounts, also after a change of the
// accounts that patches only parts of the page.
func TestPermissionEditorShowsDenialsOfSelectedAccounts(t *testing.T) {
	choices := []storage.AccountSummary{summary("north", "North Store", accounts.StatusActive), summary("south", "South Store", accounts.StatusActive)}
	deniedAt := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	denied := denialsByAccount{"south": {"CriarPedidoAction": deniedAt}}
	render := func(selected string) (page, patch string) {
		t.Helper()
		form := buildPermissionForm(storage.Credential{ID: "partner"}, choices, url.Values{"account": {selected}}, admin.FormError{}, denied)
		var first, second strings.Builder
		if err := permissionsFields("/p", "csrf", form).Render(t.Context(), &first); err != nil {
			t.Fatal(err)
		}
		if err := editorStatus("/p", form).Render(t.Context(), &second); err != nil {
			t.Fatal(err)
		}
		return first.String(), second.String()
	}
	const notice = "Olist denied this operation for South Store on"
	page, patch := render("north")
	mustContain(t, "other account", page, `id="denials-CriarPedidoAction"`)
	mustNotContain(t, "other account", page+patch, notice, "Denied by Olist")
	page, patch = render("south")
	for what, body := range map[string]string{"page": page, "patch": patch} {
		assertDashboardTime(t, body, deniedAt, true, false)
		mustContain(t, what, body, `id="denials-CriarPedidoAction"`, notice, "27 Nov 2026 UTC", "Denied by Olist")
	}
}

func TestPermissionEditorLoadsAccountsWithEqualAccess(t *testing.T) {
	f := newCredentialsFixture(t)
	partner := &f.store.list[0]
	partner.Accounts = []string{"north", "south"}
	for _, grant := range slices.Clone(partner.Grants) {
		grant.AccountSlug = "south"
		partner.Grants = append(partner.Grants, grant)
	}
	const path = "/credentials/partner/permissions?account=north&account=south"
	body := f.get(path, http.StatusOK)
	mustContain(t, "equal access", body, "Edit access to North Store and South Store", `name="edit" value="north"`, `name="edit" value="south"`, `value="south" checked`)
	if got := strings.Count(body, `name="reviewed"`); got != 2 {
		t.Errorf("revisions = %d, want one for each loaded filter", got)
	}
	mustNotContain(t, "equal access", body, "Remove access to")

	partner.Grants[1].FixedFilters = nil
	body = f.get(path, http.StatusOK)
	mustContain(t, "other access", body, "Edit access to North Store<", "Remove access to North Store?")
	mustNotContain(t, "other access", body, `name="edit" value="south"`, `value="south" checked`)
}

// From the dialog of a credential, the editor opens in the dialog, and a save
// or a removal shows the credential there again.
func TestEditorInTheCredentialDialog(t *testing.T) {
	f := newCredentialsFixture(t)
	send := func(method, path string, values url.Values) string {
		t.Helper()
		var req *http.Request
		if values == nil {
			req = httptest.NewRequest(method, "/operator"+path, nil)
			req.AddCookie(f.session)
		} else {
			values.Set("csrf", f.csrf)
			req = newFormRequest(method, "/operator"+path, values, f.session)
		}
		req.Header.Set("Datastar-Request", "true")
		req.Header.Set(dialogHeader, "1")
		res := serve(f.handler, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s %s = %d", method, path, res.Code)
		}
		return res.Body.String()
	}
	body := send(http.MethodGet, "/credentials/partner/permissions?account=north&datastar=%7B%7D", nil)
	mustContain(t, "editor in the dialog", body, "datastar-patch-elements", `id="detail-title"`, ">Edit access<", `id="detail-body"`, `id="permissions-form"`,
		"history.replaceState(null, &#39;&#39;, &#34;/operator/credentials/partner/permissions?account=north&#34;)", "X-Detail-Dialog", "data-leaves", `id="remove"`)
	mustNotContain(t, "editor in the dialog", body, "<!doctype html>", `id="detail-dialog"`, "datastar=")

	// The same address without the dialog is a page of its own.
	page := f.get("/credentials/partner/permissions?account=north", http.StatusOK)
	mustContain(t, "editor page", page, "<!doctype html>", `id="permissions-form"`, "Edit access to North Store")
	mustNotContain(t, "editor page", page, "X-Detail-Dialog", `id="detail-body"`)

	saved := url.Values{"edit": {"north"}, "account": {"north"}, "scope": {receivablesRead}, admin.FilterField(listReceivables, "situacao"): {"atrasadas"}}
	body = send(http.MethodPost, "/credentials/partner/permissions", saved)
	mustContain(t, "saved in the dialog", body, `id="detail-body"`, "Collection partner</h2>", "Access of ", " saved.", `id="credential-row-partner"`)
	mustNotContain(t, "saved in the dialog", body, `"goto"`)

	// A rejected save and a confirmation stay in the editor.
	body = send(http.MethodPost, "/credentials/partner/permissions", url.Values{"account": {"north"}})
	mustContain(t, "rejected in the dialog", body, `id="permissions-form"`, "Choose at least one module capability.", "X-Detail-Dialog")
	saved["scope"] = []string{listReceivables, "orders:insert_edit"}
	body = send(http.MethodPost, "/credentials/partner/permissions", saved)
	mustContain(t, "confirmation in the dialog", body, `id="permissions-confirm"`)
	mustNotContain(t, "confirmation in the dialog", body, `id="detail-body"`)

	body = send(http.MethodPost, "/credentials/partner/accounts/north/remove", url.Values{})
	mustContain(t, "removed in the dialog", body, `id="detail-body"`, "Access removed.", `id="credential-row-partner"`)
}

func TestRemoveAccess(t *testing.T) {
	f := newCredentialsFixture(t)
	code, location, _ := f.post("/credentials/partner/accounts/north/remove", nil)
	if code != http.StatusSeeOther || location != "/operator/credentials/partner" || !slices.Equal(f.store.changes, []string{"credential.account_remove"}) {
		t.Fatalf("remove = %d %q %v", code, location, f.store.changes)
	}
	if code, location, _ = f.post("/credentials/partner/accounts/south/remove", nil); code != http.StatusSeeOther || location != "/operator/credentials" || len(f.store.changes) != 1 {
		t.Fatalf("remove of an ungranted account = %d %q", code, location)
	}
}
