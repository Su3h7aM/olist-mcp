package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func accountsHandler(t *testing.T, list ...storage.AccountSummary) (http.Handler, *securityAccountStore, *http.Cookie, string) {
	t.Helper()
	baseStore, users := testUsers(t)
	store := &securityAccountStore{loginStore: baseStore, list: list}
	budgets, err := ratelimit.NewRegistry(ratelimit.Config{DefaultReadPercent: 45, DefaultWritePercent: 35, Burst: 3, MaxConcurrent: 2, MaxBlock: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Options{Base: "/operator", Secure: true, Users: users,
		Accounts: admin.NewAccounts(store, &browserBoundAuth{}), Activity: admin.NewActivity(nil, budgets)})
	session, csrf := signInSession(t, handler, "/operator")
	return handler, store, session, csrf
}

func summary(slug, name string, status accounts.Status) storage.AccountSummary {
	return storage.AccountSummary{
		Account: accounts.Account{ID: "id-" + slug, Slug: slug, Name: name, Status: status}, ClientID: "client-" + slug,
	}
}

func cookieNamed(res *http.Response, suffix string) *http.Cookie {
	for _, cookie := range res.Cookies() {
		if strings.HasSuffix(cookie.Name, suffix) {
			return cookie
		}
	}
	return nil
}

func mustContain(t *testing.T, what, body string, fragments ...string) {
	t.Helper()
	for _, fragment := range fragments {
		if !strings.Contains(body, fragment) {
			t.Errorf("%s: missing %q", what, fragment)
		}
	}
}

func TestSignedInLoginAndSignedOutNotice(t *testing.T) {
	handler, _, session, csrf := accountsHandler(t, summary("north", "North", accounts.StatusActive))
	if res := sendForm(handler, http.MethodGet, "/operator/login", nil, session); res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/operator/" {
		t.Fatalf("login page with a session = %d %q", res.Code, res.Header().Get("Location"))
	}
	out := sendForm(handler, http.MethodPost, "/operator/logout", url.Values{"csrf": {csrf}}, session)
	note := cookieNamed(out.Result(), "gateway_notice")
	if out.Code != http.StatusSeeOther || note == nil {
		t.Fatalf("logout = %d, notice cookie %v", out.Code, note)
	}
	page := sendForm(handler, http.MethodGet, "/operator/login", nil, note)
	mustContain(t, "login after sign out", page.Body.String(), "Signed out.")
}

func TestNotFoundKeepsSignedInHeader(t *testing.T) {
	handler, _, session, _ := accountsHandler(t)
	res := sendForm(handler, http.MethodGet, "/operator/missing", nil, session)
	if res.Code != http.StatusNotFound {
		t.Fatalf("missing page = %d", res.Code)
	}
	mustContain(t, "404 with a session", res.Body.String(), "Sign out")
	if anonymous := sendForm(handler, http.MethodGet, "/operator/missing", nil); strings.Contains(anonymous.Body.String(), "Sign out") {
		t.Fatal("404 without a session shows Sign out")
	}
}

func TestAccountPageStates(t *testing.T) {
	failedAt := time.Now().Add(-2 * time.Hour)
	pending := summary("north", "North Store", accounts.StatusPendingAuthorization)
	pending.Failure, pending.FailedAt = accounts.FailureClient, &failedAt
	active := summary("south", "South Store", accounts.StatusActive)
	active.Authorized, active.HasTokens = true, true
	retried := summary("east", "East Store", accounts.StatusActive)
	retried.Authorized, retried.HasTokens, retried.Failure, retried.FailedAt = true, true, accounts.FailureDenied, &failedAt
	changed := summary("west", "West Store", accounts.StatusActive)
	changed.Authorized, changed.HasTokens, changed.CredentialsUnverified = true, true, true
	twin := summary("west_2", "West Store", accounts.StatusDisabled)
	handler, _, session, _ := accountsHandler(t, pending, active, retried, changed, twin)
	page := func(slug string) string { return openRow(t, handler, "/accounts/"+slug, session) }

	// The list sorts by name and shows every ID, so two accounts that share a
	// name stay apart.
	list := sendForm(handler, http.MethodGet, "/operator/", nil, session).Body.String()
	if e, n, w := strings.Index(list, "account-row-east"), strings.Index(list, "account-row-north"), strings.Index(list, `account-row-west"`); e < 0 || e > n || n > w {
		t.Error("the list is not sorted by name")
	}
	mustContain(t, "list", list, ">west_2</code>", ">west</code>", "Last authorization attempt failed", "New credentials not verified yet")

	body := page("north")
	mustContain(t, "failed pending account", body,
		"Last authorization attempt failed", "2 h ago", "did not accept the client ID or secret", "Pending authorization",
		`ID <code`, "client-north", "Delete North Store?", "This removes North Store and its client credentials.",
		"API calls for North Store stop until you enable the account again.")
	if n := strings.Count(body, ">Edit credentials </button>"); n != 1 {
		t.Errorf("rejected credentials show Edit credentials %d times, want once", n)
	}
	if strings.Contains(body, "Authorize in Olist") || strings.Contains(body, "Authorization failed") || strings.Contains(body, "<select") {
		t.Error("rejected credentials offer a retry, show the failure as a status, or keep the native select")
	}
	if strings.Contains(body, "The tokens are kept.") || strings.Contains(body, "<code class=\"font-mono\">north</code>") {
		t.Error("the dialogs mention tokens without tokens or name the raw ID")
	}
	body = page("south")
	mustContain(t, "active account", body, "Disable South Store?", "The tokens are kept.", "Reauthorize")
	if strings.Contains(body, "Delete South Store?") || strings.Contains(body, "attempt failed") || strings.Contains(body, "not verified") {
		t.Error("an authorized account offers delete or shows a failure")
	}

	body = page("east")
	mustContain(t, "failed retry", body, "Last authorization attempt failed", "Reauthorize in Olist", ">Active<")

	body = page("west")
	mustContain(t, "unverified credentials", body, "New credentials not verified yet.", ">Active<")
	if n := strings.Count(body, ">Reauthorize </button>"); n != 1 {
		t.Errorf("unverified credentials show Reauthorize %d times, want once", n)
	}
}

func TestAddPage(t *testing.T) {
	handler, _, session, _ := accountsHandler(t, summary("north", "North", accounts.StatusActive))
	body := sendForm(handler, http.MethodGet, "/operator/add", nil, session).Body.String()
	mustContain(t, "add page", body, "data-warn-unsaved", "novalidate", `pattern="`+accounts.SlugPattern+`"`, `href="/operator/"`)
	mustNotContain(t, "add page", body, "account-row-", ">Add account </a>")
}

func TestAccountFormsShowErrorsInline(t *testing.T) {
	handler, store, session, csrf := accountsHandler(t, summary("north", "North", accounts.StatusPendingAuthorization))
	post := func(path string, values url.Values) (int, string) {
		values.Set("csrf", csrf)
		res := sendForm(handler, http.MethodPost, path, values, session)
		return res.Code, res.Body.String()
	}

	code, body := post("/operator/accounts/north/rename", url.Values{"name": {"  "}})
	if code != http.StatusBadRequest {
		t.Fatalf("empty rename = %d", code)
	}
	mustContain(t, "empty rename", body, `id="rename-name-note" class="text-xs text-destructive"`, ">Enter an account name.</p>", `aria-invalid="true"`)
	_, body = post("/operator/accounts/north/rename", url.Values{"name": {strings.Repeat("é", admin.MaxNameLength+1)}})
	mustContain(t, "long rename", body, "Use at most 256 characters.")

	const secret = "fake-typed-secret"
	code, body = post("/operator/accounts", url.Values{"slug": {"Bad Slug"}, "name": {"West"}, "client_id": {"client"}, "client_secret": {secret}})
	if code != http.StatusBadRequest || strings.Contains(body, secret) {
		t.Fatalf("rejected add = %d, or it shows the secret again", code)
	}
	mustContain(t, "rejected add", body, `id="add-slug-note" class="text-xs text-destructive"`, ">"+admin.SlugRule+"</p>", "Enter the client secret again.", `value="West"`, "novalidate", ">Cancel </a>")

	_, body = post("/operator/accounts", url.Values{"slug": {"west"}, "name": {"West"}, "client_id": {"client"}})
	mustContain(t, "first add without a secret", body, ">"+admin.MissingSecret+"</p>")
	if strings.Contains(body, "again") {
		t.Error("a secret that was never typed is asked for again")
	}
	if store.mutations != 0 {
		t.Fatalf("rejected forms caused %d mutations", store.mutations)
	}

	if code, _ = post("/operator/accounts/north/credentials", url.Values{"client_id": {"new-client"}, "client_secret": {""}}); code != http.StatusSeeOther || store.mutations != 1 {
		t.Fatalf("client ID change that keeps the secret = %d, mutations %d", code, store.mutations)
	}
	if code, _ = post("/operator/accounts/north/credentials", url.Values{"client_id": {"new-client"}, "client_secret": {secret}}); code != http.StatusSeeOther || store.mutations != 2 {
		t.Fatalf("credentials change = %d, mutations %d", code, store.mutations)
	}
	_, body = post("/operator/accounts/north/credentials", url.Values{"client_id": {" "}, "client_secret": {secret}})
	mustContain(t, "rejected credentials", body, "Type the new client secret again", ">"+admin.MissingClientID+"</p>")
}

func TestAccountBudgetUsesDefaultOrOverride(t *testing.T) {
	handler, store, session, csrf := accountsHandler(t, summary("north", "North", accounts.StatusActive))
	const page = "/operator/accounts/north"
	body := sendForm(handler, http.MethodGet, page, nil, session).Body.String()
	mustContain(t, "budget defaults", body, "Default (45%)", "Default (35%)", "Leave a field blank to use the default.")
	mustNotContain(t, "unknown rates", body, "calls/min")
	edit := func(read, write string) (int, string) {
		t.Helper()
		res := sendForm(handler, http.MethodPost, page+"/budget", url.Values{
			"csrf": {csrf}, admin.BudgetReadField: {read}, admin.BudgetWriteField: {write},
		}, session)
		return res.Code, res.Body.String()
	}
	if code, body := edit("0", "101"); code != http.StatusBadRequest || strings.Count(body, admin.BudgetPercentRule) != 2 || store.mutations != 0 {
		t.Fatalf("invalid budget response = %d, changes = %d", code, store.mutations)
	}
	if code, _ := edit("100", ""); code != http.StatusSeeOther || store.list[0].BudgetShare != (accounts.BudgetShare{ReadPercent: 100}) {
		t.Fatalf("optional budget response = %d, share = %+v", code, store.list[0].BudgetShare)
	}
	body = sendForm(handler, http.MethodGet, page, nil, session).Body.String()
	mustContain(t, "read override", body, `value="100"`)
	if code, _ := edit("", "25"); code != http.StatusSeeOther || store.list[0].BudgetShare != (accounts.BudgetShare{WritePercent: 25}) {
		t.Fatalf("read reset response = %d, share = %+v", code, store.list[0].BudgetShare)
	}
}

func TestRejectedAddAccountPatchesNotesWithoutValues(t *testing.T) {
	handler, store, session, csrf := accountsHandler(t, summary("north", "North", accounts.StatusPendingAuthorization))
	const secret = "fictional form secret"
	values := url.Values{"csrf": {csrf}, "slug": {"Invalid Slug"}, "client_secret": {secret}}
	req := newFormRequest(http.MethodPost, "/operator/accounts", values, session)
	req.Header.Set("Datastar-Request", "true")
	req.Header.Set(dialogHeader, "true")
	res := serve(handler, req)
	if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("rejected Datastar response: %d %q", res.Code, res.Header().Get("Content-Type"))
	}
	body := res.Body.String()
	mustContain(t, "Datastar errors", body, "mode replace", `id="add-name-note" class="text-xs text-destructive" data-field-error data-field-focus`,
		admin.MissingName, admin.SlugRule, admin.MissingClientID, `id="add-client_secret-note"`, "field.focus()")
	mustNotContain(t, "Datastar errors", body, "<form", "<input", "<dialog", secret, values.Get("slug"), "Enter the client secret again.")

	page := sendForm(handler, http.MethodPost, "/operator/accounts", values, session)
	if page.Code != http.StatusBadRequest || store.mutations != 0 {
		t.Fatalf("rejected forms: plain POST status %d, storage writes %d", page.Code, store.mutations)
	}
	mustContain(t, "plain errors", page.Body.String(), `value="Invalid Slug"`, admin.MissingName, admin.SlugRule, admin.MissingClientID, "Enter the client secret again.")
	mustNotContain(t, "plain errors", page.Body.String(), secret)
}

func TestDeleteAccountOnlyBeforeAuthorization(t *testing.T) {
	authorized := summary("south", "South", accounts.StatusDisabled)
	authorized.Authorized = true
	handler, store, session, csrf := accountsHandler(t, summary("north", "North", accounts.StatusPendingAuthorization), authorized)
	res := sendForm(handler, http.MethodPost, "/operator/accounts/south/delete", url.Values{"csrf": {csrf}}, session)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/operator/accounts/south" || store.mutations != 0 {
		t.Fatalf("delete of an authorized account = %d %q", res.Code, res.Header().Get("Location"))
	}
	res = sendForm(handler, http.MethodPost, "/operator/accounts/north/delete", url.Values{"csrf": {csrf}}, session)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/operator/" || store.mutations != 1 {
		t.Fatalf("delete = %d %q", res.Code, res.Header().Get("Location"))
	}
	if res := sendForm(handler, http.MethodPost, "/operator/accounts/north/delete", url.Values{}, session); res.Code != http.StatusForbidden {
		t.Fatalf("delete without CSRF = %d", res.Code)
	}
}
