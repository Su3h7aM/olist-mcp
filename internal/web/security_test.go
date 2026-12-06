package web

import (
	"bytes"
	"context"
	"crypto/subtle"
	"html"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type securityAccountStore struct {
	*loginStore
	list      []storage.AccountSummary
	mutations int
}

func (s *securityAccountStore) AccountSummaries(context.Context) ([]storage.AccountSummary, error) {
	return s.list, nil
}

func (s *securityAccountStore) mutate() error {
	s.mutations++
	return nil
}

func (s *securityAccountStore) AddAccount(_ context.Context, slug, name, _ string, _ []byte, _ storage.AuditEvent) (accounts.Account, error) {
	return accounts.Account{ID: "acc-new", Slug: slug, Name: name, Status: accounts.StatusPendingAuthorization}, s.mutate()
}

func (s *securityAccountStore) RenameAccount(context.Context, string, string, storage.AuditEvent) error {
	return s.mutate()
}

func (s *securityAccountStore) UpdateBudgetSchedule(_ context.Context, slug string, schedule *accounts.Schedule, _ storage.AuditEvent) (string, error) {
	for i := range s.list {
		if s.list[i].Slug == slug {
			s.list[i].Budget = schedule
			return s.list[i].ID, s.mutate()
		}
	}
	return "", storage.ErrNotFound
}

func (s *securityAccountStore) DisableAccount(context.Context, string, storage.AuditEvent) error {
	return s.mutate()
}

func (s *securityAccountStore) EnableAccount(context.Context, string, storage.AuditEvent) error {
	return s.mutate()
}

func (s *securityAccountStore) UpdateClientCredentials(context.Context, string, string, []byte, storage.AuditEvent) error {
	return s.mutate()
}

func (s *securityAccountStore) DeleteAccount(_ context.Context, slug string, _ storage.AuditEvent) error {
	if account, ok := findAccount(s.list, slug); ok && account.Authorized {
		return storage.ErrAccountAuthorized
	}
	return s.mutate()
}

type browserBoundAuth struct {
	nonceHash []byte
	consumed  bool
}

func (a *browserBoundAuth) AuthorizeFor(_ context.Context, _ string, actor *storage.AuthorizationActor) (string, error) {
	a.nonceHash = append([]byte(nil), actor.BrowserNonceHash...)
	a.consumed = false
	return "https://consent.example/auth?state=fake-state", nil
}

func (a *browserBoundAuth) CompleteAuthorization(_ context.Context, q url.Values, browserNonceHash []byte, _ netip.Addr) oauth.AuthorizationResult {
	if a.consumed || q.Get("state") != "fake-state" || len(a.nonceHash) == 0 || subtle.ConstantTimeCompare(a.nonceHash, browserNonceHash) != 1 {
		return oauth.AuthorizationResult{Status: http.StatusBadRequest, Message: "Invalid or expired authorization state"}
	}
	a.consumed = true
	return oauth.AuthorizationResult{Status: http.StatusOK, AccountID: "acc-1", ActorID: "user-id", Message: "Account empresa_01 is authorized."}
}

func assertSecurityHeaders(t *testing.T, path string, h http.Header) {
	t.Helper()
	for name, want := range map[string]string{
		"Cache-Control":          "no-store",
		"CDN-Cache-Control":      "no-store",
		"Referrer-Policy":        "no-referrer",
		"X-Content-Type-Options": "nosniff",
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s: header %s = %q, want %q", path, name, got, want)
		}
	}
	csp := h.Get("Content-Security-Policy")
	for _, directive := range []string{"default-src 'self'", "object-src 'none'", "base-uri 'none'", "frame-ancestors 'none'", "form-action 'self'"} {
		if !strings.Contains(csp, directive) {
			t.Errorf("%s: CSP %q missing %q", path, csp, directive)
		}
	}
}

// securityDashboard is a dashboard under /operator with one account.
func securityDashboard(t *testing.T, name string, status accounts.Status, auth *browserBoundAuth) (http.Handler, *securityAccountStore) {
	t.Helper()
	base, users := testUsers(t)
	store := &securityAccountStore{loginStore: base, list: []storage.AccountSummary{{
		Account: accounts.Account{ID: "acc-1", Slug: "empresa_01", Name: name, Status: status},
	}}}
	return New(Options{
		Base:          "/operator",
		ConsentOrigin: "https://consent.example",
		Secure:        true,
		StateTTL:      5 * time.Minute,
		Users:         users,
		Accounts:      admin.NewAccounts(store, auth),
	}), store
}

func TestSecurityHeadersAndHostileNameEscaping(t *testing.T) {
	const hostileName = `Acme <script>alert("xss")</script> 'quoted' & co`
	handler, _ := securityDashboard(t, hostileName, accounts.StatusPendingAuthorization, &browserBoundAuth{})
	sessionCookie, _ := signInSession(t, handler, "/operator")

	for _, path := range []string{"/operator/login", "/operator/add", "/operator/accounts/empresa_01", "/operator/oauth/callback", "/operator/missing"} {
		res := sendForm(handler, http.MethodGet, path, nil, sessionCookie)
		assertSecurityHeaders(t, path, res.Header())
	}

	page := sendForm(handler, http.MethodGet, "/operator/accounts/empresa_01", nil, sessionCookie)
	if page.Code != http.StatusOK {
		t.Fatalf("account page = %d", page.Code)
	}
	body := page.Body.String()
	if strings.Contains(body, "<script>") || strings.Contains(body, `alert("xss")`) {
		t.Fatalf("unescaped hostile account name in HTML")
	}
	if !strings.Contains(body, html.EscapeString(hostileName)) {
		t.Fatalf("escaped hostile account name missing from HTML")
	}
}

func TestUnauthenticatedRefusalOnAllProtectedRoutes(t *testing.T) {
	handler, store := securityDashboard(t, "Empresa", accounts.StatusActive, &browserBoundAuth{})

	routes := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/operator/"},
		{http.MethodGet, "/operator/add"},
		{http.MethodGet, "/operator/accounts/empresa_01"},
		{http.MethodPost, "/operator/logout"},
		{http.MethodPost, "/operator/accounts"},
		{http.MethodPost, "/operator/accounts/empresa_01/rename"},
		{http.MethodPost, "/operator/accounts/empresa_01/disable"},
		{http.MethodPost, "/operator/accounts/empresa_01/enable"},
		{http.MethodPost, "/operator/accounts/empresa_01/authorize"},
		{http.MethodPost, "/operator/accounts/empresa_01/credentials"},
		{http.MethodPost, "/operator/accounts/empresa_01/delete"},
		{http.MethodGet, "/operator/credentials"},
		{http.MethodGet, "/operator/credentials/add"},
		{http.MethodPost, "/operator/credentials"},
		{http.MethodGet, "/operator/credentials/id"},
		{http.MethodPost, "/operator/credentials/id/rate"},
		{http.MethodPost, "/operator/credentials/id/revoke"},
		{http.MethodGet, "/operator/credentials/id/permissions"},
		{http.MethodPost, "/operator/credentials/id/permissions"},
		{http.MethodPost, "/operator/credentials/id/permissions/check"},
		{http.MethodPost, "/operator/credentials/id/accounts/empresa_01/remove"},
		{http.MethodGet, "/operator/log"},
		{http.MethodGet, "/operator/log/stream"},
		{http.MethodGet, "/operator/log/1"},
		{http.MethodGet, "/operator/usage"},
		{http.MethodGet, "/operator/audit"},
		{http.MethodPost, "/operator/accounts/empresa_01/budget"},
		{http.MethodPost, "/operator/accounts/empresa_01/budget/rows"},
		{http.MethodPost, "/operator/accounts/empresa_01/budget/preview"},
		{http.MethodGet, "/operator/sync"},
		{http.MethodGet, "/operator/sync/empresa_01"},
		{http.MethodPost, "/operator/sync/empresa_01/retry"},
		{http.MethodGet, "/operator/accounts/live"},
		{http.MethodGet, "/operator/credentials/live"},
		{http.MethodGet, "/operator/sync/live"},
		{http.MethodGet, "/operator/sync/empresa_01/live"},
		{http.MethodGet, "/operator/log/live"},
		{http.MethodGet, "/operator/usage/live"},
		{http.MethodGet, "/operator/audit/live"},
	}
	for _, rt := range routes {
		res := sendForm(handler, rt.method, rt.path, url.Values{"slug": {"empresa_02"}, "name": {"Other"}})
		// A page that was asked for comes back after the sign-in; the first
		// page needs no mention.
		want := "/operator/login"
		if rt.method == http.MethodGet && rt.path != "/operator/" {
			want += "?" + url.Values{returnField: {rt.path}}.Encode()
		}
		if res.Code != http.StatusSeeOther || res.Header().Get("Location") != want {
			t.Errorf("%s %s without session = %d location=%q, want 303 %s", rt.method, rt.path, res.Code, res.Header().Get("Location"), want)
		}
	}
	if store.mutations != 0 {
		t.Fatalf("unauthenticated requests caused %d mutations", store.mutations)
	}
}

func TestOAuthCallbackRequiresBrowserCookie(t *testing.T) {
	auth := &browserBoundAuth{}
	handler, _ := securityDashboard(t, "Empresa", accounts.StatusPendingAuthorization, auth)
	sessionCookie, csrf := signInSession(t, handler, "/operator")

	start := sendForm(handler, http.MethodPost, "/operator/accounts/empresa_01/authorize", url.Values{"csrf": {csrf}}, sessionCookie)
	if start.Code != http.StatusSeeOther {
		t.Fatalf("authorize = %d", start.Code)
	}
	var oauthCookie *http.Cookie
	for _, c := range start.Result().Cookies() {
		if c.Name == "__Secure-gateway_oauth" {
			oauthCookie = c
		}
	}
	if oauthCookie == nil {
		t.Fatal("missing __Secure-gateway_oauth cookie")
	}
	if !oauthCookie.HttpOnly || !oauthCookie.Secure || oauthCookie.SameSite != http.SameSiteLaxMode || oauthCookie.Path != "/operator/oauth/callback" || oauthCookie.MaxAge != 300 {
		t.Fatalf("unsafe oauth cookie: %+v", oauthCookie)
	}
	if bytes.Contains(auth.nonceHash, []byte(oauthCookie.Value)) {
		t.Fatal("raw browser nonce was stored instead of its hash")
	}

	// Callback without the browser cookie fails and does not consume state.
	noCookie := sendForm(handler, http.MethodGet, "/operator/oauth/callback?state=fake-state&code=fake-code", nil)
	if noCookie.Code != http.StatusBadRequest || auth.consumed {
		t.Fatalf("callback without cookie = %d consumed=%v", noCookie.Code, auth.consumed)
	}

	// Callback with a wrong browser cookie fails, clears the cookie, and does not consume state.
	wrongCookie := &http.Cookie{Name: oauthCookie.Name, Value: "wrong-nonce"}
	wrong := sendForm(handler, http.MethodGet, "/operator/oauth/callback?state=fake-state&code=fake-code", nil, wrongCookie)
	if wrong.Code != http.StatusBadRequest || auth.consumed {
		t.Fatalf("callback with wrong cookie = %d consumed=%v", wrong.Code, auth.consumed)
	}

	// Callback with the right browser cookie succeeds and clears the cookie.
	ok := sendForm(handler, http.MethodGet, "/operator/oauth/callback?state=fake-state&code=fake-code", nil, oauthCookie)
	if ok.Code != http.StatusOK || !auth.consumed {
		t.Fatalf("callback with right cookie = %d consumed=%v", ok.Code, auth.consumed)
	}
	cleared := false
	for _, c := range ok.Result().Cookies() {
		if c.Name == "__Secure-gateway_oauth" && c.MaxAge < 0 && c.Path == "/operator/oauth/callback" {
			cleared = true
		}
	}
	if !cleared {
		t.Fatal("oauth cookie was not cleared on callback")
	}
}
