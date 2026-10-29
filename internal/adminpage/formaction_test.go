package adminpage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/su3h7am/olist-mcp/internal/owner"
)

// formAction extracts the form-action directive from a Content-Security-Policy.
func formAction(t *testing.T, csp string) string {
	t.Helper()
	for _, directive := range strings.Split(csp, ";") {
		directive = strings.TrimSpace(directive)
		if strings.HasPrefix(directive, "form-action ") {
			return strings.TrimPrefix(directive, "form-action ")
		}
	}
	t.Fatalf("no form-action directive in %q", csp)
	return ""
}

// TestFormActionPolicyNamesOnlyBareOrigins keeps the builder narrow. A browser
// applies form-action to the redirect after a POST, so an origin has to be
// named for the redirect to work, but a malformed value must never widen the
// policy or inject another directive.
func TestFormActionPolicyNamesOnlyBareOrigins(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want string
	}{
		{"none", nil, "'self'"},
		{"https origin", []string{"https://accounts.tiny.com.br"}, "'self' https://accounts.tiny.com.br"},
		{"path and query are dropped", []string{"https://accounts.tiny.com.br/realms/x?a=1"}, "'self' https://accounts.tiny.com.br"},
		{"loopback with port", []string{"http://127.0.0.1:19876/callback"}, "'self' http://127.0.0.1:19876"},
		{"host is lower cased", []string{"https://Accounts.Tiny.com.br"}, "'self' https://accounts.tiny.com.br"},
		{"userinfo is dropped", []string{"https://user:pw@accounts.tiny.com.br"}, "'self' https://accounts.tiny.com.br"},
		{"empty", []string{""}, "'self'"},
		{"relative", []string{"/admin/connect"}, "'self'"},
		{"no host", []string{"https://"}, "'self'"},
		{"wrong scheme", []string{"javascript:alert(1)", "ftp://x.example", "data:text/html,x"}, "'self'"},
		{"wildcard is not an origin", []string{"*"}, "'self'"},
		{"directive injection", []string{"https://a.example; script-src *"}, "'self'"},
		{"source injection", []string{"https://a.example 'unsafe-inline'"}, "'self'"},
		{"quote injection", []string{"https://a'.example"}, "'self'"},
		{"two valid origins", []string{"https://a.example", "http://localhost:1"}, "'self' https://a.example http://localhost:1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			csp := formActionPolicy(tc.in...)
			if got := formAction(t, csp); got != tc.want {
				t.Fatalf("form-action = %q, want %q", got, tc.want)
			}
			// Only form-action may change: everything else stays as shipped.
			rest := strings.Replace(csp, "form-action "+tc.want, "form-action 'self'", 1)
			if rest != contentSecurityPolicy {
				t.Fatalf("policy changed outside form-action:\n got %q\nwant %q", rest, contentSecurityPolicy)
			}
		})
	}
}

// newConnectFixture builds a handler whose Connect button redirects to origin.
func newConnectFixture(t *testing.T, connectOrigin string) (*Handler, *owner.Manager) {
	t.Helper()
	mgr, err := owner.New(owner.Config{PasswordHash: makeTestHash(t, testPassword), PublicOrigin: testOrigin})
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{
		Owner:         mgr,
		Connect:       testConnectHandler(t, mgr),
		Accounts:      sampleAccounts(t),
		ConnectOrigin: connectOrigin,
	})
	if err != nil {
		t.Fatal(err)
	}
	return h, mgr
}

// TestDashboardAllowsTheProviderRedirect is the regression for the Connect
// button that did nothing: the browser blocked the redirect to the Olist login
// page because form-action allowed only this origin.
func TestDashboardAllowsTheProviderRedirect(t *testing.T) {
	h, _ := newConnectFixture(t, "https://accounts.tiny.com.br")
	c := loginSession(t, h, testPassword)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, dashboardRequest(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard = %d", rec.Code)
	}
	if got := formAction(t, rec.Header().Get("Content-Security-Policy")); got != "'self' https://accounts.tiny.com.br" {
		t.Fatalf("dashboard form-action = %q", got)
	}
}

// TestOnlyTheDashboardNamesTheProvider makes sure the widening is not applied to
// pages that have no reason for it: the login form and error pages keep 'self'.
func TestOnlyTheDashboardNamesTheProvider(t *testing.T) {
	h, _ := newConnectFixture(t, "https://accounts.tiny.com.br")

	login := httptest.NewRecorder()
	h.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/admin/login", nil))
	if got := formAction(t, login.Header().Get("Content-Security-Policy")); got != "'self'" {
		t.Fatalf("login form-action = %q, want 'self'", got)
	}

	missing := httptest.NewRecorder()
	h.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/admin/nope", nil))
	if got := formAction(t, missing.Header().Get("Content-Security-Policy")); got != "'self'" {
		t.Fatalf("404 form-action = %q, want 'self'", got)
	}
}

// TestDashboardKeepsSelfWithoutAValidConnectOrigin covers a missing or garbage
// setting: the page must stay at the strict default rather than widen.
func TestDashboardKeepsSelfWithoutAValidConnectOrigin(t *testing.T) {
	for _, origin := range []string{"", "not a url", "javascript:alert(1)", "https://a.example; script-src *"} {
		h, _ := newConnectFixture(t, origin)
		c := loginSession(t, h, testPassword)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, dashboardRequest(c))
		if got := formAction(t, rec.Header().Get("Content-Security-Policy")); got != "'self'" {
			t.Fatalf("origin %q gave form-action %q", origin, got)
		}
	}
}

// TestConsentPageNamesTheClientCallbackOrigin is the same regression for the
// consent page: approving redirects the browser to the client's registered
// callback, a different origin, which the browser would otherwise block.
func TestConsentPageNamesTheClientCallbackOrigin(t *testing.T) {
	approver := &fakeApprover{redirect: "http://127.0.0.1:19876/callback?x=1", state: "s"}
	main, consent, _ := newConsentFixture(t, approver, consentAccountsFixture())
	c := loginSession(t, main, testPassword)

	r := httptest.NewRequest(http.MethodGet, "/admin/consent?id=req-1", nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("consent = %d", rec.Code)
	}
	if got := formAction(t, rec.Header().Get("Content-Security-Policy")); got != "'self' http://127.0.0.1:19876" {
		t.Fatalf("consent form-action = %q", got)
	}
}

// TestConsentPageStaysStrictWhenTheRequestIsUnknown covers a request that has
// expired or never existed: nothing is allowed beyond this origin, and the page
// does not reveal why.
func TestConsentPageStaysStrictWhenTheRequestIsUnknown(t *testing.T) {
	approver := &fakeApprover{redirectErr: context.DeadlineExceeded}
	main, consent, _ := newConsentFixture(t, approver, consentAccountsFixture())
	c := loginSession(t, main, testPassword)

	r := httptest.NewRequest(http.MethodGet, "/admin/consent?id=req-1", nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if got := formAction(t, rec.Header().Get("Content-Security-Policy")); got != "'self'" {
		t.Fatalf("consent form-action = %q, want 'self'", got)
	}
}

// TestConsentPageIgnoresAHostileRedirectValue makes sure a stored redirect URI
// that is not a plain origin cannot inject policy into the consent page.
func TestConsentPageIgnoresAHostileRedirectValue(t *testing.T) {
	approver := &fakeApprover{redirect: "https://a.example; script-src * 'unsafe-inline'"}
	main, consent, _ := newConsentFixture(t, approver, consentAccountsFixture())
	c := loginSession(t, main, testPassword)

	r := httptest.NewRequest(http.MethodGet, "/admin/consent?id=req-1", nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	csp := rec.Header().Get("Content-Security-Policy")
	if got := formAction(t, csp); got != "'self'" {
		t.Fatalf("form-action = %q, want 'self'", got)
	}
	// The shipped policy has no script-src, so one appearing means a directive
	// was injected through the redirect value.
	if strings.Contains(csp, "script-src") {
		t.Fatalf("policy was injected: %q", csp)
	}
}
