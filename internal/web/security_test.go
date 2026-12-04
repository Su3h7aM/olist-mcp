package web

import (
	"bytes"
	"context"
	"crypto/subtle"
	"html"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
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

func (s *securityAccountStore) AddAccount(_ context.Context, slug, name, _ string, _ []byte, _ storage.AuditEvent) (accounts.Account, error) {
	s.mutations++
	return accounts.Account{ID: "acc-new", Slug: slug, Name: name, Status: accounts.StatusPendingAuthorization}, nil
}

func (s *securityAccountStore) RenameAccount(_ context.Context, _, _ string, _ storage.AuditEvent) error {
	s.mutations++
	return nil
}

func (s *securityAccountStore) UpdateBudgetSchedule(_ context.Context, slug string, schedule *accounts.Schedule, _ storage.AuditEvent) (string, error) {
	for i := range s.list {
		if s.list[i].Slug == slug {
			s.mutations++
			s.list[i].Budget = schedule
			return s.list[i].ID, nil
		}
	}
	return "", storage.ErrNotFound
}

func (s *securityAccountStore) DisableAccount(_ context.Context, _ string, _ storage.AuditEvent) error {
	s.mutations++
	return nil
}

func (s *securityAccountStore) EnableAccount(_ context.Context, _ string, _ storage.AuditEvent) error {
	s.mutations++
	return nil
}

func (s *securityAccountStore) UpdateClientCredentials(_ context.Context, _, _ string, _ []byte, _ storage.AuditEvent) error {
	s.mutations++
	return nil
}

func (s *securityAccountStore) DeleteAccount(_ context.Context, slug string, _ storage.AuditEvent) error {
	if account, ok := findAccount(s.list, slug); ok && account.Authorized {
		return storage.ErrAccountAuthorized
	}
	s.mutations++
	return nil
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

func signInSession(t *testing.T, handler http.Handler, base string) (*http.Cookie, string) {
	t.Helper()
	page := sendForm(handler, http.MethodGet, base+"/login", nil)
	loginCookie := page.Result().Cookies()[0]
	res := sendForm(handler, http.MethodPost, base+"/login", url.Values{
		"csrf":     {loginCookie.Value},
		"username": {"operator"},
		"password": {examplePassword},
	}, loginCookie)
	if res.Code != http.StatusSeeOther {
		t.Fatalf("login = %d", res.Code)
	}
	for _, c := range res.Result().Cookies() {
		if strings.HasSuffix(c.Name, "gateway_session") && c.MaxAge > 0 {
			return c, admin.SessionCSRF(c.Value)
		}
	}
	t.Fatal("missing session cookie")
	return nil, ""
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

func TestSecurityHeadersAndHostileNameEscaping(t *testing.T) {
	baseStore, users := testUsers(t)
	const hostileName = `Acme <script>alert("xss")</script> 'quoted' & co`
	store := &securityAccountStore{
		loginStore: baseStore,
		list: []storage.AccountSummary{{
			Account: accounts.Account{
				ID:     "acc-1",
				Slug:   "empresa_01",
				Name:   hostileName,
				Status: accounts.StatusPendingAuthorization,
			},
		}},
	}
	handler := New(Options{
		Base:          "/operator",
		ConsentOrigin: "https://consent.example",
		Secure:        true,
		StateTTL:      5 * time.Minute,
		Users:         users,
		Accounts:      admin.NewAccounts(store, &browserBoundAuth{}),
	})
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
	baseStore, users := testUsers(t)
	store := &securityAccountStore{
		loginStore: baseStore,
		list: []storage.AccountSummary{{
			Account: accounts.Account{ID: "acc-1", Slug: "empresa_01", Name: "Empresa", Status: accounts.StatusActive},
		}},
	}
	handler := New(Options{
		Base:     "/operator",
		Secure:   true,
		Users:    users,
		Accounts: admin.NewAccounts(store, &browserBoundAuth{}),
	})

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

func TestDashboardRejectsMultipartForm(t *testing.T) {
	baseStore, users := testUsers(t)
	store := &securityAccountStore{loginStore: baseStore}
	handler := New(Options{Base: "/operator", Users: users, Accounts: admin.NewAccounts(store, nil)})
	sessionCookie, csrf := signInSession(t, handler, "/operator")
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("csrf", csrf); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/operator/accounts", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.AddCookie(sessionCookie)
	res := serve(handler, req)
	if res.Code != http.StatusUnsupportedMediaType || !strings.Contains(res.Body.String(), "URL-encoded form") || store.mutations != 0 {
		t.Fatalf("multipart form = %d %q with %d mutations", res.Code, res.Body, store.mutations)
	}
}

func TestOAuthCallbackRequiresBrowserCookie(t *testing.T) {
	baseStore, users := testUsers(t)
	store := &securityAccountStore{
		loginStore: baseStore,
		list: []storage.AccountSummary{{
			Account: accounts.Account{ID: "acc-1", Slug: "empresa_01", Name: "Empresa", Status: accounts.StatusPendingAuthorization},
		}},
	}
	auth := &browserBoundAuth{}
	handler := New(Options{
		Base:     "/operator",
		Secure:   true,
		StateTTL: 5 * time.Minute,
		Users:    users,
		Accounts: admin.NewAccounts(store, auth),
	})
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

// completedAuth ends every authorization with one result.
type completedAuth struct {
	admin.Authorization
	result oauth.AuthorizationResult
}

func (a completedAuth) CompleteAuthorization(context.Context, url.Values, []byte, netip.Addr) oauth.AuthorizationResult {
	return a.result
}

type failureStore struct {
	*securityAccountStore
	failures []accounts.Failure
}

func (s *failureStore) RecordAuthorizationFailure(_ context.Context, _ string, failure accounts.Failure, _ storage.AuditEvent) error {
	s.failures = append(s.failures, failure)
	return nil
}

// A reverse proxy replaces a 502 answer with its own page, so the callback of a
// known account always answers with the page that leads back to it.
func TestOAuthCallbackFailureStatus(t *testing.T) {
	baseStore, users := testUsers(t)
	for _, test := range []struct {
		name   string
		result oauth.AuthorizationResult
		want   int
	}{
		{"consent denied", oauth.AuthorizationResult{Status: http.StatusBadRequest, AccountID: "acc-1", Failure: accounts.FailureDenied}, http.StatusOK},
		{"token exchange", oauth.AuthorizationResult{Status: http.StatusBadGateway, AccountID: "acc-1", Failure: accounts.FailureClient}, http.StatusOK},
		{"token response", oauth.AuthorizationResult{Status: http.StatusBadGateway, AccountID: "acc-1", Failure: accounts.FailureError}, http.StatusOK},
		{"save", oauth.AuthorizationResult{Status: http.StatusInternalServerError, AccountID: "acc-1", Failure: accounts.FailureError}, http.StatusOK},
		{"unknown state", oauth.AuthorizationResult{Status: http.StatusBadRequest, Message: "Invalid or expired authorization state"}, http.StatusBadRequest},
		{"unknown account", oauth.AuthorizationResult{Status: http.StatusBadGateway, AccountID: "gone", Message: "Token exchange failed", Failure: accounts.FailureClient}, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &failureStore{securityAccountStore: &securityAccountStore{
				loginStore: baseStore,
				list: []storage.AccountSummary{{
					Account: accounts.Account{ID: "acc-1", Slug: "empresa_01", Name: "Empresa", Status: accounts.StatusPendingAuthorization},
				}},
			}}
			handler := New(Options{Base: "/operator", Users: users, Accounts: admin.NewAccounts(store, completedAuth{result: test.result})})
			res := sendForm(handler, http.MethodGet, "/operator/oauth/callback?state=fake-state&code=fake-code", nil,
				&http.Cookie{Name: "gateway_oauth", Value: "fake-nonce"})
			if res.Code != test.want {
				t.Fatalf("callback = %d, want %d", res.Code, test.want)
			}
			body := res.Body.String()
			back := strings.Contains(body, `http-equiv="refresh"`) && strings.Contains(body, "/operator/accounts/empresa_01")
			if back != (test.want == http.StatusOK) {
				t.Errorf("way back to the account = %v: %s", back, body)
			}
			if !back && !strings.Contains(body, test.result.Message) {
				t.Errorf("problem page without its message: %s", body)
			}
			for _, cookie := range res.Result().Cookies() {
				if strings.HasSuffix(cookie.Name, "gateway_notice") && cookie.MaxAge > 0 {
					t.Error("a failed authorization set a notice")
				}
			}
			var want []accounts.Failure
			if test.result.AccountID != "" {
				want = []accounts.Failure{test.result.Failure}
			}
			if !slices.Equal(store.failures, want) {
				t.Errorf("recorded failures = %v, want %v", store.failures, want)
			}
		})
	}
}
