package adminpage

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/admin"
	"github.com/su3h7am/olist-mcp/internal/oauthstate"
	"github.com/su3h7am/olist-mcp/internal/owner"
	"github.com/su3h7am/olist-mcp/internal/store"
	"github.com/su3h7am/olist-mcp/internal/tokenstore"
	"golang.org/x/crypto/argon2"
	"golang.org/x/oauth2"
)

const (
	testPassword = "correct horse battery staple 2026"
	testOrigin   = "https://olist.example.com"
)

// fakeTokenStore satisfies olistauth.TokenStore without persistence.
type fakeTokenStore struct{}

func (fakeTokenStore) Get(context.Context, string) (tokenstore.Token, error) {
	return tokenstore.Token{}, nil
}

func (fakeTokenStore) Put(context.Context, string, tokenstore.Token) error { return nil }

// makeTestHash builds an argon2id PHC string within the owner's accepted
// bounds, mirroring the technique in internal/owner/owner_test.go.
func makeTestHash(t *testing.T, password string) string {
	t.Helper()
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	key := argon2.IDKey([]byte(password), salt, 1, 8192, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", 8192, 1, 1,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

func testConnectHandler(t *testing.T, mgr *owner.Manager) *admin.Handler {
	t.Helper()
	registry, err := oauthstate.New(10*time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	cfg := oauth2.Config{
		ClientID:     "test-client",
		ClientSecret: "test-secret",
		RedirectURL:  testOrigin + "/admin/callback",
		Endpoint:     oauth2.Endpoint{AuthURL: "https://provider.example/auth", TokenURL: "https://provider.example/token"},
	}
	h, err := admin.New(
		mgr.Owner,
		func(a string) (oauth2.Config, bool) { return cfg, a == "account-a" },
		registry,
		fakeTokenStore{},
	)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func newFixture(t *testing.T, accounts func(context.Context) ([]Account, error)) (*Handler, *owner.Manager) {
	t.Helper()
	mgr, err := owner.New(owner.Config{PasswordHash: makeTestHash(t, testPassword), PublicOrigin: testOrigin})
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{Owner: mgr, Connect: testConnectHandler(t, mgr), Accounts: accounts})
	if err != nil {
		t.Fatal(err)
	}
	return h, mgr
}

func emptyAccounts(context.Context) ([]Account, error) { return nil, nil }

// loginSession posts the password and returns the session cookie.
func loginSession(t *testing.T, h *Handler, password string) *http.Cookie {
	t.Helper()
	form := url.Values{"password": {password}}
	r := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", testOrigin)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login returned %d, want 303", rec.Code)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == owner.CookieName {
			return c
		}
	}
	t.Fatal("login set no session cookie")
	return nil
}

// dashboardRequest builds an authenticated GET for the dashboard.
func dashboardRequest(c *http.Cookie) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/admin/", nil)
	r.Header.Set("Origin", testOrigin)
	if c != nil {
		r.AddCookie(c)
	}
	return r
}

func csrfFor(t *testing.T, mgr *owner.Manager, c *http.Cookie) string {
	t.Helper()
	r := dashboardRequest(c)
	token, err := mgr.CSRFToken(r)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func checkSecurityHeaders(t *testing.T, hdr http.Header) {
	t.Helper()
	want := map[string]string{
		"Cache-Control":           "no-store",
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
		"X-Content-Type-Options":  "nosniff",
		"Content-Security-Policy": "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'",
	}
	for k, v := range want {
		if got := hdr.Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestNewRequiresDeps(t *testing.T) {
	mgr, err := owner.New(owner.Config{PasswordHash: makeTestHash(t, testPassword), PublicOrigin: testOrigin})
	if err != nil {
		t.Fatal(err)
	}
	connect := testConnectHandler(t, mgr)
	full := Config{Owner: mgr, Connect: connect, Accounts: emptyAccounts}
	if _, err := New(full); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	bad := []Config{
		{Connect: connect, Accounts: emptyAccounts},
		{Owner: mgr, Accounts: emptyAccounts},
		{Owner: mgr, Connect: connect},
	}
	for i, c := range bad {
		if _, err := New(c); err == nil {
			t.Fatalf("config %d accepted without a required field", i)
		}
	}
}

func TestUnauthenticatedDashboardRedirects(t *testing.T) {
	h, _ := newFixture(t, emptyAccounts)
	for _, path := range []string{"/admin", "/admin/"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusSeeOther {
			t.Fatalf("GET %s returned %d, want 303", path, rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/admin/login" {
			t.Fatalf("GET %s redirected to %q, want /admin/login", path, loc)
		}
		checkSecurityHeaders(t, rec.Header())
	}
}

func TestLoginPageRenders(t *testing.T) {
	h, _ := newFixture(t, emptyAccounts)
	r := httptest.NewRequest(http.MethodGet, "/admin/login", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("login page returned %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `<form method="post" action="/admin/login">`) {
		t.Fatal("login page lacks the password form")
	}
	if !strings.Contains(body, `name="password"`) {
		t.Fatal("login page lacks the password field")
	}
	if strings.Contains(strings.ToLower(body), "csrf") {
		t.Fatal("login page should carry no CSRF token")
	}
	checkSecurityHeaders(t, rec.Header())

	// The generic error appears only for ?error=1.
	errReq := httptest.NewRequest(http.MethodGet, "/admin/login?error=1", nil)
	errRec := httptest.NewRecorder()
	h.ServeHTTP(errRec, errReq)
	if errRec.Code != http.StatusOK || !strings.Contains(errRec.Body.String(), "Sign-in failed") {
		t.Fatal("?error=1 must show the generic failure notice")
	}

	// Submitted values are never echoed back.
	evil := "/admin/login?error=<script>alert(1)</script>"
	evilReq := httptest.NewRequest(http.MethodGet, evil, nil)
	evilRec := httptest.NewRecorder()
	h.ServeHTTP(evilRec, evilReq)
	if evilBody := evilRec.Body.String(); strings.Contains(evilBody, "<script>") {
		t.Fatal("login page reflected query input")
	}
}

func TestLoginDelegation(t *testing.T) {
	h, _ := newFixture(t, emptyAccounts)
	c := loginSession(t, h, testPassword)
	if c == nil || c.Value == "" {
		t.Fatal("delegation to owner.Login produced no session")
	}
}

func TestWrongMethodReturns405WithAllow(t *testing.T) {
	h, mgr := newFixture(t, emptyAccounts)
	authed := func(method, path string) *http.Request {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Origin", testOrigin)
		return r
	}
	_ = mgr
	cases := []struct {
		method, path, allow string
		auth                bool
	}{
		{http.MethodDelete, "/admin/login", "GET, POST", false},
		{http.MethodPut, "/admin/login", "GET, POST", false},
		{http.MethodGet, "/admin/logout", "POST", false},
		{http.MethodGet, "/admin/connect", "POST", false},
		{http.MethodPost, "/admin", "GET", false},
		{http.MethodPost, "/admin/", "GET", false},
	}
	for _, tc := range cases {
		var r *http.Request
		if tc.auth {
			r = authed(tc.method, tc.path)
		} else {
			r = httptest.NewRequest(tc.method, tc.path, nil)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s returned %d, want 405", tc.method, tc.path, rec.Code)
		}
		if got := rec.Header().Get("Allow"); got != tc.allow {
			t.Errorf("%s %s Allow = %q, want %q", tc.method, tc.path, got, tc.allow)
		}
		checkSecurityHeaders(t, rec.Header())
	}
}

func TestUnknownPath404(t *testing.T) {
	h, _ := newFixture(t, emptyAccounts)
	for _, path := range []string{"/admin/nope", "/admin/login/extra", "/other"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s returned %d, want 404", path, rec.Code)
		}
		checkSecurityHeaders(t, rec.Header())
	}
}

func sampleAccounts() func(context.Context) ([]Account, error) {
	return func(context.Context) ([]Account, error) {
		return []Account{
			{
				ID:          "account-a",
				DisplayName: "<script>alert(1)</script>",
				Coverage: []store.Coverage{
					{AccountID: "account-a", Resource: "orders", SyncClass: "incremental", Status: store.StatusComplete, LastSuccessAt: time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)},
					{AccountID: "account-a", Resource: "products", SyncClass: "full", Status: store.StatusPartial},
				},
			},
			{ID: "account-b", DisplayName: "Second account"},
		}, nil
	}
}

func TestDashboardRendersAccounts(t *testing.T) {
	h, mgr := newFixture(t, sampleAccounts())
	c := loginSession(t, h, testPassword)
	r := dashboardRequest(c)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard returned %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"account-a", "account-b", "orders", "complete", "2026-10-29T12:00:00Z", "never", `action="/admin/connect"`, `action="/admin/logout"`} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard body lacks %q", want)
		}
	}
	if strings.Contains(body, "<script>") {
		t.Fatal("dashboard emitted raw markup from a display name")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatal("dashboard did not escape the display name")
	}
	// The session CSRF token must appear in the forms.
	token := csrfFor(t, mgr, c)
	if strings.Count(body, token) < 2 {
		t.Fatal("dashboard forms lack the session CSRF token")
	}
	if !strings.Contains(body, `name="csrf_token"`) || !strings.Contains(body, `name="account" value="account-a"`) {
		t.Fatal("connect form lacks the hidden account and csrf_token fields")
	}
	checkSecurityHeaders(t, rec.Header())
}

func TestConnectDelegation(t *testing.T) {
	h, mgr := newFixture(t, emptyAccounts)
	c := loginSession(t, h, testPassword)
	token := csrfFor(t, mgr, c)
	form := url.Values{"account": {"account-a"}, "csrf_token": {token}}
	r := httptest.NewRequest(http.MethodPost, "/admin/connect", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", testOrigin)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("connect returned %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "https://provider.example/auth") {
		t.Fatalf("connect redirected to %q, want the provider consent URL", loc)
	}
}

func TestAccountsErrorRendersFixedMessage(t *testing.T) {
	secret := "db-connection-string-super-secret-9f3a"
	h, _ := newFixture(t, func(context.Context) ([]Account, error) {
		return nil, fmt.Errorf("opening %s: boom", secret)
	})
	c := loginSession(t, h, testPassword)
	r := dashboardRequest(c)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard with failing accounts returned %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Account data is temporarily unavailable") {
		t.Fatal("dashboard lacks the fixed accounts-error message")
	}
	if strings.Contains(body, secret) || strings.Contains(body, "boom") {
		t.Fatal("dashboard leaked the accounts error text")
	}
	if strings.Contains(body, "<table") {
		t.Fatal("dashboard rendered a table despite the accounts error")
	}
	checkSecurityHeaders(t, rec.Header())
}
