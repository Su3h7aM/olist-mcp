package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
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
		"history.replaceState", "el.showModal()", `href="/operator/log?`+filtered+`" aria-label="Close"`, "192.0.2.9")
	mustNotContain(t, "patch", patch, "<html", "log-results", "data-back")

	page := f.get("/log/7?live=1&account=north", http.StatusOK)
	mustContain(t, "page load", page, "<html", `id="log-results"`, "log/stream?account=north", `<dialog id="detail-dialog"`,
		`data-back="/operator/log?`+filtered+`"`, "<title>Listar contas a receber · Olist Gateway</title>")

	// A row that is gone ends on the 404 page.
	gone := openRow(t, f.handler, "/log/8", f.session)
	mustContain(t, "gone row", gone, "datastar-patch-signals", `"goto":"/operator/log/8"`)
}

func TestListsOpenAccountsAndCredentials(t *testing.T) {
	f := newCredentialsFixture(t)
	home := f.get("/", http.StatusOK)
	mustContain(t, "accounts", home, `id="accounts-title"`, "Add account", `data-bind:filter`, `data-filter="north store north"`, `id="account-row-north"`, `href="/operator/accounts/north" data-on:click=`)
	mustNotContain(t, "accounts", home, "<dialog")

	list := f.get("/credentials", http.StatusOK)
	mustContain(t, "credentials", list, `id="credentials-title"`, "Add credential", `href="/operator/credentials/partner" data-on:click=`, "1 account", "No access", "Revoked")
	mustNotContain(t, "credentials", list, "<dialog")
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
