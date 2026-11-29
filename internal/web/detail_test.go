package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// openRow gets a detail as a click in a list does.
func openRow(t *testing.T, handler http.Handler, path string, session *http.Cookie) string {
	t.Helper()
	req := newFormRequest(http.MethodGet, "/operator"+path, nil, session)
	req.Header.Set("Datastar-Request", "true")
	res := serve(handler, req)
	if got := res.Header().Get("Content-Type"); res.Code != http.StatusOK || got != "text/event-stream" {
		t.Fatalf("open %s = %d %q", path, res.Code, got)
	}
	return res.Body.String()
}

// A click in a list gets the dialog alone, so the list stays as it is; the
// same address as a page load shows the list with the dialog over it.
func TestRowDetailByClickAndByAddress(t *testing.T) {
	f := newActivityFixture(t)
	f.activity.add(logEntry(7, "/v1/contas-receber", 200))
	const filtered = "account=north&amp;live=1"

	list := f.get("/log?live=1&account=north", http.StatusOK)
	mustContain(t, "list", list, `<div id="detail"></div>`,
		`href="/operator/log/7?`+filtered+`" data-on:click="evt.button === 0`,
		`@get(&#34;/operator/log/7?account=north\u0026live=1&#34;))"`)
	mustNotContain(t, "list", list, "<dialog id=\"detail-dialog\"")

	patch := openRow(t, f.handler, "/log/7?live=1&account=north", f.session)
	mustContain(t, "patch", patch, "datastar-patch-elements", `<div id="detail">`, `<dialog id="detail-dialog"`, `aria-labelledby="detail-title"`,
		"history.replaceState", "el.showModal()", `href="/operator/log?`+filtered+`" aria-label="Close"`, "192.0.2.9",
		`<title id="page-title">Listar contas a receber · Olist Gateway</title>`)
	mustNotContain(t, "patch", patch, "<html", "log-results", `data-back="`)

	page := f.get("/log/7?live=1&account=north", http.StatusOK)
	mustContain(t, "page load", page, "<html", `id="log-results"`, "log/stream?account=north", `<dialog id="detail-dialog"`,
		`data-back="/operator/log?`+filtered+`"`, `<title id="page-title">Listar contas a receber · Olist Gateway</title>`)

	// A row that is gone ends on the 404 page.
	gone := openRow(t, f.handler, "/log/8", f.session)
	mustContain(t, "gone row", gone, "datastar-patch-signals", `"goto":"/operator/log/8"`)
}

func TestListsOpenAccountsAndCredentials(t *testing.T) {
	f := newCredentialsFixture(t)
	home := f.get("/", http.StatusOK)
	mustContain(t, "accounts", home, `id="accounts-title"`, "Add account", `data-bind:filter`, `data-filter="north store north"`, `id="account-row-north"`, `href="/operator/accounts/north" data-on:click=`)
	mustNotContain(t, "accounts", home, `id="detail-dialog"`)

	list := f.get("/credentials", http.StatusOK)
	mustContain(t, "credentials", list, `id="credentials-title"`, "Add credential", `href="/operator/credentials/partner" data-on:click=`, "1 account", "No access", "Revoked")
	mustNotContain(t, "credentials", list, `id="detail-dialog"`)
	// Names sort the list.
	if agent, partner, old := strings.Index(list, "credential-row-empty"), strings.Index(list, "credential-row-partner"), strings.Index(list, "credential-row-old"); agent < 0 || agent > partner || partner > old {
		t.Error("the credentials are not sorted by name")
	}

	patch := openRow(t, f.handler, "/accounts/north", f.session)
	mustContain(t, "account patch", patch, `<dialog id="detail-dialog"`, "North Store", "client-north")
	mustNotContain(t, "account patch", patch, "<html", "account-row-")

	page := f.get("/accounts/north", http.StatusOK)
	mustContain(t, "account page", page, `id="account-row-north"`, `data-back="/operator/"`)

	// A rejected form answers with the list and the open dialog.
	code, _, body := f.post("/credentials/partner/rate", url.Values{"rate": {"zero"}})
	if code != http.StatusBadRequest {
		t.Fatalf("bad rate = %d", code)
	}
	mustContain(t, "rejected rate", body, `id="credential-row-partner"`, `<dialog id="detail-dialog"`, `data-back="/operator/credentials"`)
}

// The end of a long list is a link to the next page. A Datastar request for it
// gets the rows to append and the link after, so the page loads on scroll;
// without scripts, the link pages as before.
func TestLogLoadsOlderRequestsAsTheOperatorScrolls(t *testing.T) {
	f := newActivityFixture(t)
	for id := range int64(admin.RequestPageSize + 5) {
		f.activity.add(logEntry(id+1, "/v1/contas-receber", 200))
	}
	page := f.get("/log?account=north", http.StatusOK)
	mustContain(t, "first page", page, `<ul id="log-rows"`, `id="log-more"`, ">Older requests</a>",
		`data-on-intersect="@get(&#34;/operator/log?account=north\u0026before=6&#34;, {requestCancellation: &#39;cleanup&#39;})"`, `href="/operator/log?account=north&amp;before=6"`)

	patch := openRow(t, f.handler, "/log?account=north&before=6", f.session)
	mustContain(t, "next page", patch, "datastar-patch-elements", "mode append", "selector #log-rows", `id="log-row-5"`, `id="log-row-1"`, `id="log-more"`)
	mustNotContain(t, "next page", patch, "<html", `id="log-results"`, "Older requests")

	// A next page with a wrong period loads nothing.
	req := newFormRequest(http.MethodGet, "/operator/log?before=6&period=custom&from=yesterday", nil, f.session)
	req.Header.Set("Datastar-Request", "true")
	if res := serve(f.handler, req); res.Code != http.StatusBadRequest {
		t.Errorf("a wrong next page = %d, want 400", res.Code)
	}
}

func TestAuditLoadsOlderActionsAsTheOperatorScrolls(t *testing.T) {
	f := newActivityFixture(t)
	at := time.Now().Add(-time.Hour)
	for id := range int64(admin.AuditPageSize + 1) {
		f.activity.audit = append(f.activity.audit, storage.AuditEntry{ID: 100 - id, OccurredAt: at, Action: "user.login"})
	}
	mustContain(t, "first page", f.get("/audit", http.StatusOK), `<ol id="audit-rows"`, `data-on-intersect="@get(&#34;/operator/audit?before=51&#34;, {requestCancellation: &#39;cleanup&#39;})"`)
	patch := openRow(t, f.handler, "/audit?before=51", f.session)
	mustContain(t, "next page", patch, "mode append", "selector #audit-rows", `id="audit-more"`)
}
