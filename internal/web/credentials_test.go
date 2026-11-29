package web

import (
	"context"
	"crypto/sha256"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const (
	listReceivables = "ListarContasReceberAction"
	getReceivable   = "ObterContaReceberAction"
)

// credentialStore is a fake of the credential persistence that records the
// last change.
type credentialStore struct {
	list    []storage.Credential
	changes []string
	granted []storage.OperationGrant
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

func (s *credentialStore) SetCredentialPermissions(_ context.Context, id string, _ []string, _ []storage.OperationGrant, event storage.AuditEvent) error {
	return s.change(id, event)
}

func (s *credentialStore) SetCredentialAccountPermissions(_ context.Context, id string, _ []string, grants []storage.OperationGrant, _ []string, event storage.AuditEvent) error {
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
		{ID: "partner", Name: "Collection partner", TokenPrefix: "olgw_partner1", Status: storage.CredentialStatusActive, RatePerMinute: &rate, Accounts: []string{"north"}, CreatedAt: time.Now().Add(-48 * time.Hour), Operations: []storage.OperationGrant{
			{AccountSlug: "north", OperationID: listReceivables, Method: "GET", FixedFilters: map[string][]string{"situacao": {"atrasadas"}}},
			{AccountSlug: "north", OperationID: getReceivable, Method: "GET"},
		}},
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
	mustContain(t, "add page", body, `href="/operator/credentials"`, `data-missing="`+admin.MissingCredentialName+`"`)

	f.store.list = nil
	res := sendForm(f.handler, http.MethodGet, "/operator/credentials", nil, f.session)
	if res.Header().Get("Location") != "/operator/credentials/add" {
		t.Fatalf("home without credentials goes to %q", res.Header().Get("Location"))
	}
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
		`name="account" value="north" checked`, `name="op" value="`+listReceivables+`" checked`,
		`<option value="atrasadas" selected`, "2 operations selected", "A fixed filter does not limit every route",
		"Remove access to North Store?", "Select the operations that this credential can use.")
	mustContain(t, "write operations", body, `name="op" value="CriarContaReceberAction" disabled`, "this write is not supported yet", `name="op" value="CriarPedidoAction"`, `name="op" value="ExcluirOrcamentoAction"`, "Destructive")
	mustNotContain(t, "supported write operations", body, `name="op" value="CriarPedidoAction" disabled`, `name="op" value="CriarPedidoAction" checked`, `name="op" value="ExcluirOrcamentoAction" disabled`, `name="op" value="ExcluirOrcamentoAction" checked`)
	if strings.Contains(body, `name="f.CriarContaReceberAction.`) {
		t.Error("a write operation offers filters")
	}

	body = f.get("/credentials/empty/permissions", http.StatusOK)
	mustContain(t, "new access", body, ">Add access", "No operation selected")
	mustNotContain(t, "new access", body, `" checked`, "Remove access to", `name="edit"`)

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
	f.store.list[0].Operations[0].FixedFilters = map[string][]string{"gone": {"x"}}
	field := admin.FilterField(listReceivables, "gone")
	body := f.get("/credentials/partner/permissions?account=north", http.StatusOK)
	mustContain(t, "unknown filter", body, `name="`+field+`"`, `value="x"`, admin.UnknownFilter)
	code, _, body := f.post("/credentials/partner/permissions", url.Values{"account": {"north"}, "op": {listReceivables}, field: {"x"}})
	if code != http.StatusBadRequest || len(f.store.changes) != 0 {
		t.Fatalf("save with an unknown filter = %d, changes %v", code, f.store.changes)
	}
	mustContain(t, "rejected unknown filter", body, `name="`+field+`"`, admin.UnknownFilter)
}

func TestSavePermissions(t *testing.T) {
	f := newCredentialsFixture(t)
	field := admin.FilterField(listReceivables, "idVenda")
	tags := admin.FilterField(listReceivables, "marcadores")
	form := url.Values{"account": {"north", "south"}, "op": {listReceivables}, field: {"abc"}, tags: {"vip, late"}}
	code, _, body := f.post("/credentials/partner/permissions", form)
	if code != http.StatusBadRequest || len(f.store.changes) != 0 {
		t.Fatalf("bad filter = %d, changes %v", code, f.store.changes)
	}
	mustContain(t, "bad filter", body, "data-dirty", "Enter a whole number.", `value="abc"`, `value="vip, late"`, `name="account" value="south" checked`)

	for name, tc := range map[string]struct {
		form    url.Values
		message string
	}{
		"no account":             {url.Values{"op": {listReceivables}}, "Choose at least one account."},
		"no operation":           {url.Values{"account": {"north"}}, "Choose at least one operation."},
		"unsupported write":      {url.Values{"account": {"north"}, "op": {"CriarContaReceberAction"}}, "cannot be granted"},
		"filter of no operation": {url.Values{"account": {"north"}, "op": {getReceivable}, tags: {"vip"}}, "Select this operation"},
		"unknown enum":           {url.Values{"account": {"north"}, "op": {listReceivables}, admin.FilterField(listReceivables, "situacao"): {"late"}}, "Choose one of the listed values."},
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
	if got := f.store.granted[0].FixedFilters["marcadores"]; !slices.Equal(got, []string{"vip", "late"}) {
		t.Fatalf("list filter = %q", got)
	}

	// Datastar gets the form again with the error, or the next page.
	send := func(values url.Values) string {
		values.Set("csrf", f.csrf)
		req := newFormRequest(http.MethodPost, "/operator/credentials/partner/permissions", values, f.session)
		req.Header.Set("Datastar-Request", "true")
		return serve(f.handler, req).Body.String()
	}
	mustContain(t, "datastar rejection", send(url.Values{"op": {listReceivables}}), "datastar-patch-elements", `id="permissions-form"`, "Choose at least one account.")
	mustContain(t, "datastar save", send(url.Values{"edit": {"north"}, "account": {"north"}, "op": {listReceivables, getReceivable}, admin.FilterField(listReceivables, "situacao"): {"atrasadas"}}), "datastar-patch-signals", `"goto":"/operator/credentials/partner"`)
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
	form := url.Values{"edit": {"north"}, "account": {"north"}, "op": {listReceivables, getReceivable, "CriarPedidoAction", "ExcluirOrcamentoAction"}}
	code, _, body := f.post("/credentials/partner/permissions", form)
	if code != http.StatusOK || len(f.store.changes) != 0 {
		t.Fatalf("sensitive save = %d, changes %v", code, f.store.changes)
	}
	mustContain(t, "confirmation", body,
		"Let Collection partner change data in Olist?", "North Store", "Adds 1 write", "Criar pedido", "Adds 1 delete", "Excluir orçamento",
		"Removes a fixed filter", "situacao=atrasadas", "can then read the records that this filter hides", `name="op" value="CriarPedidoAction" checked`)
	mustNotContain(t, "confirmation", body, "Replaces the stored access")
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
	other["op"] = []string{"CriarPedidoAction"}
	other.Set("confirm", token)
	if code, _, body = f.post("/credentials/partner/permissions", other); code != http.StatusOK || len(f.store.changes) != 0 {
		t.Fatalf("a token confirmed another draft: %d %v", code, f.store.changes)
	}
	mustContain(t, "new confirmation", body, "Removes 2 reads")

	form.Set("confirm", token)
	code, location, _ := f.post("/credentials/partner/permissions", form)
	if code != http.StatusSeeOther || location != "/operator/credentials/partner" || len(f.store.granted) != 4 {
		t.Fatalf("confirmed save = %d %q %+v", code, location, f.store.granted)
	}
}

func TestCheckPermissionsPreviewsWithoutSaving(t *testing.T) {
	f := newCredentialsFixture(t)
	_, _, body := f.post("/credentials/partner/permissions/check", url.Values{
		"op": {listReceivables, getReceivable}, admin.FilterField(listReceivables, "situacao"): {"atrasadas"},
	})
	mustContain(t, "preview", body, `id="grant-review"`, "2 operations selected", "situacao=atrasadas", "A fixed filter does not limit every route")
	if len(f.store.changes) != 0 {
		t.Fatalf("a preview changed the store: %v", f.store.changes)
	}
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
