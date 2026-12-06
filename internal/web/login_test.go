package web

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const examplePassword = "fake test passphrase"

type loginStore struct {
	admin.UserStore
	admin.AccountStore
	// mu guards sessions, which a live view reads while the test runs.
	mu       sync.Mutex
	sessions map[string]time.Time
	user     storage.DashboardUser
	audit    []string
}

func (*loginStore) AccountSummaries(context.Context) ([]storage.AccountSummary, error) {
	return nil, nil
}

func (store *loginStore) CreateUser(_ context.Context, _, hash string, _ storage.AuditEvent) error {
	store.user = storage.DashboardUser{ID: "user-id", PasswordHash: hash}
	return nil
}

func (store *loginStore) UserByName(_ context.Context, name string) (storage.DashboardUser, error) {
	if name != "operator" {
		return storage.DashboardUser{}, storage.ErrNotFound
	}
	return store.user, nil
}

func (store *loginStore) StartSession(_ context.Context, _ storage.DashboardUser, previous, next []byte, _, expires, _ time.Time, event storage.AuditEvent) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	delete(store.sessions, string(previous))
	store.sessions[string(next)] = expires
	store.audit = append(store.audit, event.Action)
	return nil
}

func (store *loginStore) SessionUser(_ context.Context, hash []byte, now time.Time, _, _ time.Duration) (string, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	if !store.sessions[string(hash)].After(now) {
		return "", storage.ErrNotFound
	}
	return store.user.ID, nil
}

func (store *loginStore) EndSession(_ context.Context, hash []byte, event storage.AuditEvent) error {
	delete(store.sessions, string(hash))
	store.audit = append(store.audit, event.Action)
	return nil
}

func (store *loginStore) Audit(_ context.Context, event storage.AuditEvent) error {
	store.audit = append(store.audit, event.Action)
	return nil
}

func testUsers(t *testing.T) (*loginStore, *admin.Users) {
	t.Helper()
	store := &loginStore{sessions: make(map[string]time.Time)}
	users := admin.NewUsers(store)
	if err := users.Create(t.Context(), "operator", []byte(examplePassword)); err != nil {
		t.Fatal(err)
	}
	return store, users
}

var tokenPattern = regexp.MustCompile(`name="csrf" value="([a-zA-Z0-9_-]+)"`)

func newFormRequest(method, path string, form url.Values, cookies ...*http.Cookie) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}
	return req
}

func serve(handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	result := httptest.NewRecorder()
	handler.ServeHTTP(result, req)
	return result
}

func sendForm(handler http.Handler, method, path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	return serve(handler, newFormRequest(method, path, form, cookies...))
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

func TestDashboardSessionsAndCSRF(t *testing.T) {
	store, users := testUsers(t)
	handler := New(Options{Base: "/operator", Secure: true, Users: users, Accounts: admin.NewAccounts(store, nil)})
	page := sendForm(handler, "GET", "/operator/login", nil)
	loginCookie := page.Result().Cookies()[0]
	if !loginCookie.Secure || !loginCookie.HttpOnly || loginCookie.SameSite != http.SameSiteStrictMode {
		t.Fatal("unsafe login cookie")
	}
	csrf := tokenPattern.FindStringSubmatch(page.Body.String())[1]
	values := url.Values{"username": {"operator"}, "password": {examplePassword}}
	if result := sendForm(handler, "POST", "/operator/login?csrf="+csrf, values, loginCookie); result.Code != http.StatusForbidden {
		t.Fatalf("login with query token = %d", result.Code)
	}
	values.Set("csrf", csrf)
	first := sendForm(handler, "POST", "/operator/login", values, loginCookie)
	if first.Code != http.StatusSeeOther || first.Header().Get("Location") != "/operator/" {
		t.Fatalf("first login = %d", first.Code)
	}
	firstCookie := first.Result().Cookies()[1]
	second := sendForm(handler, "POST", "/operator/login", values, loginCookie, firstCookie)
	if second.Code != http.StatusSeeOther {
		t.Fatalf("second login = %d", second.Code)
	}
	current := second.Result().Cookies()[1]
	if current.Name != "__Host-gateway_session" || current.Path != "/" || !current.Secure || !current.HttpOnly || current.SameSite != http.SameSiteStrictMode || firstCookie.Value == current.Value {
		t.Fatal("session cookie was unsafe or did not rotate")
	}
	if result := sendForm(handler, "GET", "/operator/", nil, firstCookie); result.Code != http.StatusSeeOther {
		t.Fatalf("old session = %d", result.Code)
	}
	if result := sendForm(handler, "POST", "/operator/logout", nil, current); result.Code != http.StatusForbidden {
		t.Fatalf("logout without CSRF = %d", result.Code)
	}
	page = sendForm(handler, "GET", "/operator/add", nil, current)
	csrf = tokenPattern.FindStringSubmatch(page.Body.String())[1]
	form := url.Values{"csrf": {csrf}}
	if result := sendForm(handler, "POST", "/operator/logout", form, current); result.Code != http.StatusSeeOther || result.Result().Cookies()[0].MaxAge >= 0 {
		t.Fatalf("logout = %d", result.Code)
	}
	hash := sha256.Sum256([]byte(current.Value))
	if len(store.sessions) != 0 || strings.Join(store.audit, ",") != "user.login,user.login,user.logout" {
		t.Fatal("logout did not remove the session or audit the change")
	}
	store.sessions[string(hash[:])] = time.Now().Add(-time.Minute)
	if result := sendForm(handler, "GET", "/operator/", nil, current); result.Code != http.StatusSeeOther {
		t.Fatalf("expired session = %d", result.Code)
	}
}

func TestCSRFNonSafeMethodsAndCrossOrigin(t *testing.T) {
	_, users := testUsers(t)
	handler := New(Options{Users: users})
	sessionCookie, csrf := signInSession(t, handler, "")

	// PUT and DELETE without a CSRF token are refused on authenticated handlers.
	d := dashboard{users: users}
	called := false
	protected := d.authenticated(func(w http.ResponseWriter, _ *http.Request, _ session) error {
		called = true
		w.WriteHeader(http.StatusOK)
		return nil
	})
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		if res := sendForm(protected, method, "/resource", nil, sessionCookie); res.Code != http.StatusForbidden {
			t.Fatalf("%s without CSRF = %d, want 403", method, res.Code)
		}
	}
	if called {
		t.Fatal("authenticated handler ran for non-safe method without CSRF")
	}

	// Cross-site POST is refused by CrossOriginProtection even with a valid CSRF token.
	for _, tc := range []struct{ target, header, value string }{
		{"/logout", "Sec-Fetch-Site", "cross-site"},
		{"http://dashboard.example/logout", "Origin", "https://evil.example"},
	} {
		req := newFormRequest(http.MethodPost, tc.target, url.Values{"csrf": {csrf}}, sessionCookie)
		req.Header.Set(tc.header, tc.value)
		if res := serve(handler, req); res.Code != http.StatusForbidden {
			t.Fatalf("cross-site POST (%s) = %d, want 403", tc.header, res.Code)
		}
	}
}
