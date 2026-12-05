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
	// idle is the idle time that each session check asked to add.
	idle []time.Duration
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

// expireSessions ends every session, as time would.
func (store *loginStore) expireSessions() {
	store.mu.Lock()
	defer store.mu.Unlock()
	clear(store.sessions)
}

func (store *loginStore) SessionUser(_ context.Context, hash []byte, now time.Time, idle, _ time.Duration) (string, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.idle = append(store.idle, idle)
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

func TestLoginRateLimit(t *testing.T) {
	_, users := testUsers(t)
	handler := New(Options{Users: users})
	page := sendForm(handler, "GET", "/login", nil)
	cookie := page.Result().Cookies()[0]
	if cookie.Secure {
		t.Fatal("local HTTP login cookie has Secure set")
	}
	sendFrom := func(ip string, values url.Values, c *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(values.Encode()))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("CF-Connecting-IP", ip)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(c)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	values := url.Values{"csrf": {cookie.Value}, "username": {"other"}, "password": {"fake rejected password"}}
	for attempt := range 8 {
		oldCookie := cookie
		result := sendFrom("198.51.100.1", values, cookie)
		if result.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", attempt, result.Code)
		}
		rotated := result.Result().Cookies()[0]
		if rotated.Value == "" || rotated.Value == oldCookie.Value {
			t.Fatalf("attempt %d did not rotate login CSRF cookie", attempt)
		}
		if bodyCSRF := tokenPattern.FindStringSubmatch(result.Body.String())[1]; bodyCSRF != rotated.Value {
			t.Fatalf("attempt %d rotated form token mismatch", attempt)
		}
		// Reusing the old form token with the rotated cookie is refused.
		if replay := sendFrom("198.51.100.1", values, rotated); replay.Code != http.StatusForbidden {
			t.Fatalf("reused old CSRF token = %d, want 403", replay.Code)
		}
		cookie = rotated
		values.Set("csrf", cookie.Value)
	}
	if result := sendFrom("198.51.100.1", values, cookie); result.Code != http.StatusTooManyRequests || result.Header().Get("Retry-After") == "" {
		t.Fatalf("rate limit = %d", result.Code)
	}
	// Another IP is not blocked by the throttled IP.
	otherPage := sendForm(handler, "GET", "/login", nil)
	otherCookie := otherPage.Result().Cookies()[0]
	otherValues := url.Values{"csrf": {otherCookie.Value}, "username": {"operator"}, "password": {examplePassword}}
	if result := sendFrom("203.0.113.2", otherValues, otherCookie); result.Code != http.StatusSeeOther {
		t.Fatalf("second IP login = %d, want 303", result.Code)
	}
}

func TestCSRFNonSafeMethodsAndCrossOrigin(t *testing.T) {
	_, users := testUsers(t)
	handler := New(Options{Users: users})

	// Sign in to get a valid session.
	page := sendForm(handler, "GET", "/login", nil)
	loginCookie := page.Result().Cookies()[0]
	loginRes := sendForm(handler, "POST", "/login", url.Values{
		"csrf":     {loginCookie.Value},
		"username": {"operator"},
		"password": {examplePassword},
	}, loginCookie)
	if loginRes.Code != http.StatusSeeOther {
		t.Fatalf("login = %d", loginRes.Code)
	}
	sessionCookie := loginRes.Result().Cookies()[1]

	// PUT and DELETE without a CSRF token are refused on authenticated handlers.
	d := dashboard{users: users}
	called := false
	protected := d.authenticated(func(w http.ResponseWriter, _ *http.Request, _ session) {
		called = true
		w.WriteHeader(http.StatusOK)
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
	req := httptest.NewRequest(http.MethodPost, "/logout", strings.NewReader(url.Values{"csrf": {admin.SessionCSRF(sessionCookie.Value)}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(sessionCookie)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST (Sec-Fetch-Site) = %d, want 403", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "http://dashboard.example/logout", strings.NewReader(url.Values{"csrf": {admin.SessionCSRF(sessionCookie.Value)}}.Encode()))
	req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req2.Header.Set("Origin", "https://evil.example")
	req2.AddCookie(sessionCookie)
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST (Origin mismatch) = %d, want 403", rec2.Code)
	}
}

func TestEmptyLoginAsksForFields(t *testing.T) {
	store, users := testUsers(t)
	handler := New(Options{Users: users})
	page := sendForm(handler, "GET", "/login", nil)
	cookie := page.Result().Cookies()[0]
	mustContain(t, "login page", page.Body.String(), "novalidate")
	for _, values := range []url.Values{{}, {"username": {"operator"}}, {"password": {examplePassword}}} {
		values.Set("csrf", cookie.Value)
		result := sendForm(handler, "POST", "/login", values, cookie)
		body := result.Body.String()
		if result.Code != http.StatusBadRequest || strings.Contains(body, "Incorrect") {
			t.Fatalf("empty login %v = %d", values, result.Code)
		}
		mustContain(t, "empty login", body, "Enter your username and password.", `aria-invalid="true"`)
	}
	if len(store.audit) != 0 {
		t.Fatalf("empty logins were audited: %v", store.audit)
	}
}
