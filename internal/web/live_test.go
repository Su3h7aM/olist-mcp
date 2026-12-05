package web

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// liveRoutes are the polls of the dashboard, with an element that each patches.
var liveRoutes = map[string]string{
	"/accounts/live":        `<ul id="account-rows"`,
	"/credentials/live":     `<ul id="credential-rows"`,
	"/sync/live":            `<ul id="sync-rows"`,
	"/sync/north/live":      `<div id="sync-detail-live"`,
	"/usage/live?period=7d": `<div id="usage-live"`,
	"/audit/live?kind=user": `<div id="audit-results"`,
	"/log/live?period=24h":  `<div id="log-results"`,
}

type liveFixture struct {
	credentialsFixture
	users    *loginStore
	activity *activityStore
	sync     *syncStore
}

func newLiveFixture(t *testing.T) liveFixture {
	t.Helper()
	base, users := testUsers(t)
	north := summary("north", "North Store", accounts.StatusActive)
	accountStore := &securityAccountStore{loginStore: base, list: []storage.AccountSummary{north}}
	credentials := &credentialStore{list: []storage.Credential{{ID: "partner", Name: "Collection partner", Status: storage.CredentialStatusActive}}}
	activity := &activityStore{accounts: accountStore.list}
	replica := &syncStore{}
	replica.add(north, synced(time.Minute, ""))
	budgets, err := ratelimit.NewRegistry(ratelimit.Config{DefaultPercent: 50, Burst: 4, MaxConcurrent: 4, MaxBlock: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Options{
		Base: "/operator", Secure: true, Users: users, Accounts: admin.NewAccounts(accountStore, nil),
		Credentials: admin.NewCredentials(credentials), Activity: admin.NewActivity(activity, budgets), Sync: admin.NewSync(replica),
	})
	session, csrf := signInSession(t, handler, "/operator")
	return liveFixture{credentialsFixture{t, handler, credentials, session, csrf}, base, activity, replica}
}

// poll asks a live route as Datastar does, with the signals of the page.
func (f liveFixture) poll(path string, session *http.Cookie) *httptest.ResponseRecorder {
	separator := "?"
	if strings.Contains(path, "?") {
		separator = "&"
	}
	req := newFormRequest(http.MethodGet, "/operator"+path+separator+"datastar=%7B%7D", nil)
	req.Header.Set("Datastar-Request", "true")
	if session != nil {
		req.AddCookie(session)
	}
	return serve(f.handler, req)
}

func TestLiveRoutesPatchTheirElements(t *testing.T) {
	f := newLiveFixture(t)
	f.activity.add(logEntry(1, "/v1/contas-receber", 200))
	f.activity.audit = []storage.AuditEntry{{ID: 9, OccurredAt: time.Now(), Actor: "operator", Action: "user.login"}}
	for path, target := range liveRoutes {
		res := f.poll(path, f.session)
		if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "text/event-stream" {
			t.Fatalf("%s = %d %q", path, res.Code, res.Header().Get("Content-Type"))
		}
		body := res.Body.String()
		mustContain(t, path, body, "datastar-patch-elements", target)
		mustNotContain(t, path, body, "<html", `id="filter"`, `id="detail"`, "<dialog id=\"detail-dialog\"")
	}
	for path, want := range map[string][]string{
		"/accounts/live":    {`id="account-row-north"`, "/operator/accounts/live"},
		"/credentials/live": {`id="credential-row-partner"`, "/operator/credentials/live"},
		"/sync/live":        {`<p id="sync-title-description"`, `id="sync-row-north"`, "1 up to date"},
		"/sync/north/live":  {"/operator/sync/north/live", "resources up to date"},
		"/usage/live":       {"Olist requests by account", "/operator/usage/live?period=24h"},
		"/audit/live":       {`id="audit-row-9"`, "Signed in"},
		"/log/live":         {`id="log-row-1"`, `id="log-poll"`},
	} {
		mustContain(t, path, f.poll(path, f.session).Body.String(), want...)
	}

	// A change shows in the next poll.
	f.activity.add(logEntry(2, "/v1/contas-receber", 500))
	mustContain(t, "new request", f.poll("/log/live", f.session).Body.String(), `id="log-row-2"`)

	// A filter form and its typed value stay out of the patch.
	mustNotContain(t, "audit form", f.poll("/audit/live?actor=oper", f.session).Body.String(), `id="audit-filters"`, "<form")
	mustNotContain(t, "log form", f.poll("/log/live", f.session).Body.String(), `<section id="log"`, "<form")
}

func TestLiveRoutesKeepTheirFilters(t *testing.T) {
	f := newLiveFixture(t)
	body := f.poll("/audit/live?kind=account&actor=+dit+&before=5", f.session).Body.String()
	if want := (storage.AuditFilter{Kind: "account", Actor: "dit", Limit: admin.AuditPageSize + 1}); f.activity.auditFilter != want {
		t.Errorf("audit filter = %+v, want %+v", f.activity.auditFilter, want)
	}
	mustContain(t, "audit", body, "/operator/audit/live?actor=+dit+\\u0026kind=account")

	body = f.poll("/log/live?account=north&status=errors&before=5&live=1", f.session).Body.String()
	filter := f.activity.filters[len(f.activity.filters)-1]
	if filter.AccountSlug != "north" || filter.MinStatus != 400 || filter.OlderThanID != 0 {
		t.Errorf("log filter = %+v", filter)
	}
	mustContain(t, "log", body, "/operator/log/live?account=north\\u0026status=errors")
	mustNotContain(t, "log", body, "Newest requests", "log/stream")

	for _, path := range []string{"/log/live?period=custom&from=yesterday", "/log/live?period=custom&to=2026-11-01T08:00"} {
		if res := f.poll(path, f.session); res.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", path, res.Code)
		}
	}
}

func TestSyncDetailPollOfAGoneAccount(t *testing.T) {
	f := newLiveFixture(t)
	res := f.poll("/sync/unknown/live", f.session)
	if res.Code != http.StatusNoContent || res.Body.Len() != 0 {
		t.Fatalf("gone account = %d %q", res.Code, res.Body.String())
	}
}

// A poll is no activity of the operator, so an unattended page signs out.
func TestLivePollsDoNotExtendTheSession(t *testing.T) {
	f := newLiveFixture(t)
	for path := range liveRoutes {
		f.users.idle = nil
		f.poll(path, f.session)
		if !slices.Equal(f.users.idle, []time.Duration{0}) {
			t.Errorf("%s: idle time added = %v, want one check that adds none", path, f.users.idle)
		}
	}
	f.users.idle = nil
	f.get("/usage", http.StatusOK)
	if !slices.Equal(f.users.idle, []time.Duration{admin.SessionIdleTimeout}) {
		t.Errorf("page: idle time added = %v", f.users.idle)
	}
}

func TestLiveRoutesRequireASession(t *testing.T) {
	f := newLiveFixture(t)
	check := func(what string, session *http.Cookie) {
		t.Helper()
		for path := range liveRoutes {
			body := f.poll(path, session).Body.String()
			mustContain(t, what+" "+path, body, "datastar-patch-signals", `"goto":"/operator/login"`)
			mustNotContain(t, what+" "+path, body, "datastar-patch-elements")
			// Without scripts the sign-in does not lead back to a poll.
			res := sendForm(f.handler, http.MethodGet, "/operator"+path, nil)
			login := res.Header().Get("Location")
			if res.Code != http.StatusSeeOther || !strings.HasPrefix(login, "/operator/login") {
				t.Errorf("%s %s = %d %q", what, path, res.Code, login)
			}
			mustContain(t, what+" sign-in after "+path, sendForm(f.handler, http.MethodGet, login, nil).Body.String(), `name="next" value="/operator/"`)
		}
	}
	check("no session", nil)
	f.users.expireSessions()
	check("expired session", f.session)
	if f.activity.filters != nil {
		t.Error("a request without a session read the log")
	}
}

func TestLivePollExpression(t *testing.T) {
	attributes := livePoll("/operator/usage/live?period=24h", fastPoll)
	want := `document.hidden || @get("/operator/usage/live?period=24h", {openWhenHidden: false, retry: 'never', requestCancellation: 'cleanup'})`
	if got := attributes["data-on-interval__duration.3s"]; got != want {
		t.Errorf("expression = %q, want %q", got, want)
	}
	if attributes[livePollMarker] != true {
		t.Error("the poll is not marked")
	}
	paused, _ := livePoll("/x", slowPoll, readingOlder("rows", "more", 50))["data-on-interval__duration.5s"].(string)
	mustContain(t, "paused poll", paused, "document.hidden || ", "getElementById('rows')?.children.length > 50",
		"querySelector('#more a')?.getBoundingClientRect().top < innerHeight", " || @get(")
}

// A failed poll must not open the dialog about a request without an answer.
func TestFailedPollsStayQuiet(t *testing.T) {
	f := newLiveFixture(t)
	mustContain(t, "body", f.get("/usage", http.StatusOK), "d.el.hasAttribute(&#39;"+livePollMarker+"&#39;)) return")
}

func TestPagesPollTheirData(t *testing.T) {
	f := newLiveFixture(t)
	f.activity.add(logEntry(1, "/v1/contas-receber", 200))
	poll := func(every, path string) string {
		return `data-on-interval__duration.` + every + `="document.hidden || @get(&#34;/operator` + path + `&#34;`
	}
	for path, want := range map[string]string{
		"/":                 poll("5s", "/accounts/live"),
		"/credentials":      poll("5s", "/credentials/live"),
		"/usage?period=7d":  poll("3s", "/usage/live?period=7d"),
		"/usage?period=bad": poll("3s", "/usage/live?period=24h"),
		"/sync":             poll("3s", "/sync/live"),
		"/sync/north":       poll("3s", "/sync/north/live"),
		"/audit":            `/operator/audit/live&#34;`,
		"/audit?kind=user":  `/operator/audit/live?kind=user&#34;`,
		"/log?period=24h":   `/operator/log/live?period=24h&#34;`,
	} {
		mustContain(t, path, f.get(path, http.StatusOK), want, "openWhenHidden: false, retry: &#39;never&#39;, requestCancellation: &#39;cleanup&#39;")
	}
	mustContain(t, "sync dialog", f.detail("north"), poll("3s", "/sync/north/live"))
	// Older pages, a stream and a period that ended do not poll.
	for _, path := range []string{"/audit?before=5", "/log?before=5", "/log?live=1", "/log?period=custom&to=2026-11-01T08:00"} {
		mustNotContain(t, path, f.get(path, http.StatusOK), "data-on-interval", "/live")
	}
	mustContain(t, "stream", f.get("/log?live=1", http.StatusOK), "Select Stop live view")
}

// A patch keeps what the list filter hid, and leaves the filter field alone.
func TestPatchedRowsKeepTheListFilter(t *testing.T) {
	f := newLiveFixture(t)
	for page, list := range map[string]string{"/": "account-rows", "/credentials": "credential-rows", "/sync": "sync-rows"} {
		body := f.get(page, http.StatusOK)
		filter, rows := strings.Index(body, `id="filter"`), strings.Index(body, `id="`+list+`"`)
		if filter < 0 || rows < filter {
			t.Errorf("%s: the filter field is not before #%s", page, list)
		}
		mustContain(t, page, body, `data-preserve-attr="style"`)
	}
}
