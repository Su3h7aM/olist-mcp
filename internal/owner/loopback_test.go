package owner

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// loopbackLogin builds a login request for an http loopback deployment. The
// shared helper targets the https test origin, which the origin check refuses.
func loopbackLogin(origin, password string) *http.Request {
	form := url.Values{"password": {password}}
	r := httptest.NewRequest(http.MethodPost, origin+"/admin/login", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", origin)
	r.RemoteAddr = testRemote
	return r
}

// TestLoopbackHTTPOriginUsesInsecureCookie covers the documented local trial:
// the whole flow runs on http://localhost, where a browser drops any cookie that
// carries the __Host- prefix or the Secure flag.
func TestLoopbackHTTPOriginUsesInsecureCookie(t *testing.T) {
	m, err := New(Config{PasswordHash: testHash, PublicOrigin: "http://localhost:8094"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	rec := doLogin(m, loopbackLogin("http://localhost:8094", testPassword))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login = %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies = %d", len(cookies))
	}
	c := cookies[0]
	if c.Name != InsecureCookieName {
		t.Fatalf("cookie name = %q, want %q", c.Name, InsecureCookieName)
	}
	if c.Secure {
		t.Fatal("Secure is set on a loopback http origin, so the browser would discard it")
	}
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatalf("cookie lost its protections: %+v", c)
	}

	// The session it sets must authenticate the next request, or login is useless.
	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(c)
	if owner, err := m.Owner(req); err != nil || owner != "owner" {
		t.Fatalf("Owner with the issued cookie = %q, %v", owner, err)
	}
}

// TestNonLoopbackHTTPOriginRejected keeps the relaxation narrow: a public host
// over plain http is a real exposure, not a local trial.
func TestNonLoopbackHTTPOriginRejected(t *testing.T) {
	for _, origin := range []string{
		"http://olist.example.com",
		"http://192.168.1.10:8094",
		"http://10.0.0.5",
		"ftp://localhost",
	} {
		if _, err := New(Config{PasswordHash: testHash, PublicOrigin: origin}); err == nil {
			t.Fatalf("origin %q accepted", origin)
		}
	}
}

// TestLoopbackHTTPOriginFormsAccepted covers the accepted spellings of a
// same-machine origin.
func TestLoopbackHTTPOriginFormsAccepted(t *testing.T) {
	for _, origin := range []string{"http://127.0.0.1:8094", "http://[::1]:8094", "HTTP://LOCALHOST:8094"} {
		if _, err := New(Config{PasswordHash: testHash, PublicOrigin: origin}); err != nil {
			t.Fatalf("origin %q rejected: %v", origin, err)
		}
	}
}

// TestOriginCheckMatchesConfiguredScheme makes sure the CSRF origin check
// compares against the loopback origin as configured, not against an https one.
func TestOriginCheckMatchesConfiguredScheme(t *testing.T) {
	m, err := New(Config{PasswordHash: testHash, PublicOrigin: "http://localhost:8094"})
	if err != nil {
		t.Fatal(err)
	}
	login := doLogin(m, loopbackLogin("http://localhost:8094", testPassword))
	c := login.Result().Cookies()[0]
	if c.Name != InsecureCookieName {
		t.Fatalf("cookie name = %q", c.Name)
	}
	csrf, err := m.CSRFToken(withCookie(httptest.NewRequest(http.MethodGet, "/admin", nil), c))
	if err != nil {
		t.Fatalf("CSRFToken: %v", err)
	}

	// A POST from the configured origin with the token is accepted.
	ok := httptest.NewRequest(http.MethodPost, "/admin/logout", strings.NewReader(""))
	ok.AddCookie(c)
	ok.Header.Set("Origin", "http://localhost:8094")
	ok.Header.Set(CSRFHeader, csrf)
	if _, err := m.Owner(ok); err != nil {
		t.Fatalf("Owner at the configured origin: %v", err)
	}

	// The same request from the https spelling of the same host is refused,
	// because origin comparison is exact.
	bad := httptest.NewRequest(http.MethodPost, "/admin/logout", strings.NewReader(""))
	bad.AddCookie(c)
	bad.Header.Set("Origin", "https://localhost:8094")
	bad.Header.Set(CSRFHeader, csrf)
	if _, err := m.Owner(bad); err == nil {
		t.Fatal("an https origin was accepted for an http deployment")
	}
}

// withCookie attaches a cookie to a request.
func withCookie(r *http.Request, c *http.Cookie) *http.Request {
	r.AddCookie(c)
	return r
}

// TestLoopbackOriginAcceptsEitherHostName covers the browser reality that
// http://localhost:8094 and http://127.0.0.1:8094 are the same server but
// different origins. Both must sign in; a different port or scheme must not.
func TestLoopbackOriginAcceptsEitherHostName(t *testing.T) {
	m, err := New(Config{PasswordHash: testHash, PublicOrigin: "http://localhost:8094"})
	if err != nil {
		t.Fatal(err)
	}
	login := doLogin(m, loopbackLogin("http://localhost:8094", testPassword))
	c := login.Result().Cookies()[0]
	csrf, err := m.CSRFToken(withCookie(httptest.NewRequest(http.MethodGet, "/admin", nil), c))
	if err != nil {
		t.Fatalf("CSRFToken: %v", err)
	}

	accepted := []string{
		"http://localhost:8094",
		"http://127.0.0.1:8094",
		"http://[::1]:8094",
	}
	for _, origin := range accepted {
		req := httptest.NewRequest(http.MethodPost, "/admin/logout", strings.NewReader(""))
		req.AddCookie(c)
		req.Header.Set("Origin", origin)
		req.Header.Set(CSRFHeader, csrf)
		if _, err := m.Owner(req); err != nil {
			t.Fatalf("origin %q refused: %v", origin, err)
		}
	}

	refused := []string{
		"http://localhost:9999",      // different port
		"https://localhost:8094",     // different scheme
		"http://evil.example.com",    // not loopback
		"http://127.0.0.1:8094/x",    // a path is not an origin
		"http://127.0.0.1:8094?a=1",  // a query is not an origin
		"http://user@127.0.0.1:8094", // userinfo is not an origin
	}
	for _, origin := range refused {
		req := httptest.NewRequest(http.MethodPost, "/admin/logout", strings.NewReader(""))
		req.AddCookie(c)
		req.Header.Set("Origin", origin)
		req.Header.Set(CSRFHeader, csrf)
		if _, err := m.Owner(req); err == nil {
			t.Fatalf("origin %q accepted", origin)
		}
	}
}

// TestPublicOriginIsComparedExactly keeps the relaxation to loopback: an https
// deployment must not accept a spelling variant.
func TestPublicOriginIsComparedExactly(t *testing.T) {
	if !originMatches("https://olist.example.com", "https://olist.example.com") {
		t.Fatal("an identical public origin was refused")
	}
	for _, origin := range []string{"http://olist.example.com", "https://OLIST.example.com:443", "https://olist.example.com:8443"} {
		if originMatches(origin, "https://olist.example.com") {
			t.Fatalf("public origin %q matched", origin)
		}
	}
}

// TestLoopbackRequestAcceptsTheHostInUse covers a browser on any local name, and
// proves a rebound public name cannot pass: the Host must also be loopback.
func TestLoopbackRequestAcceptsTheHostInUse(t *testing.T) {
	cases := []struct {
		origin, host string
		ok           bool
	}{
		{"http://localhost:8094", "localhost:8094", true},
		{"http://127.0.0.1:8094", "127.0.0.1:8094", true},
		{"http://[::1]:8094", "[::1]:8094", true},
		{"http://mypc.local:8094", "mypc.local:8094", false},
		{"http://localhost:8094", "evil.example.com", false},
		{"http://evil.example.com", "evil.example.com", false},
		{"http://localhost:8094", "localhost:9999", false},
		{"https://localhost:8094", "localhost:8094", true},
		{"http://localhost:8094/path", "localhost:8094", false},
		{"http://user@localhost:8094", "localhost:8094", false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(""))
		req.Host = tc.host
		req.Header.Set("Origin", tc.origin)
		if got := loopbackRequest(tc.origin, req); got != tc.ok {
			t.Fatalf("origin %q host %q = %v, want %v", tc.origin, tc.host, got, tc.ok)
		}
	}
}

// TestFirefoxNullOriginWithSameOriginFetchSite reproduces the real browser
// request that returned 403 on every attempt. The login page sets
// Referrer-Policy: no-referrer, and Firefox then sends "Origin: null" on a
// same-origin form POST. The browser still marks the request
// Sec-Fetch-Site: same-origin, which a page cannot forge, so it must be accepted.
func TestFirefoxNullOriginWithSameOriginFetchSite(t *testing.T) {
	m, err := New(Config{PasswordHash: testHash, PublicOrigin: "http://localhost:8094"})
	if err != nil {
		t.Fatal(err)
	}
	build := func(origin, site string) *http.Request {
		req := loopbackLogin("http://localhost:8094", testPassword)
		req.Host = "localhost:8094"
		req.Header.Del("Origin")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		return req
	}
	if rec := doLogin(m, build("null", "same-origin")); rec.Code != http.StatusSeeOther {
		t.Fatalf("Origin null + same-origin = %d, want 303", rec.Code)
	}
	// A cross-site page produces the same null Origin, but the browser labels it
	// cross-site, so it must stay refused.
	for _, site := range []string{"cross-site", "same-site", "none", ""} {
		if rec := doLogin(m, build("null", site)); rec.Code != http.StatusForbidden {
			t.Fatalf("Origin null + Sec-Fetch-Site %q = %d, want 403", site, rec.Code)
		}
	}
	// A real foreign Origin is refused even if the fetch site header claims same-origin.
	if rec := doLogin(m, build("http://evil.example.com", "same-origin")); rec.Code != http.StatusForbidden {
		t.Fatalf("foreign Origin = %d, want 403", rec.Code)
	}
}
