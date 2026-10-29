package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
}

// request sends a request with an explicit Host through the handler.
func request(h http.Handler, method, host, target string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	r.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

// TestCanonicalLoopbackHostRedirectsBrowserPages is the regression for the
// Connect button that did nothing: the admin pages were opened on 127.0.0.1
// while public_url, and so the redirect URI Olist returns to, named localhost.
func TestCanonicalLoopbackHostRedirectsBrowserPages(t *testing.T) {
	h := canonicalLoopbackHost(okHandler(), "http://localhost:8094")
	cases := []struct {
		name, host, target, want string
	}{
		{"dashboard", "127.0.0.1:8094", "/admin", "http://localhost:8094/admin"},
		{"admin subpath", "127.0.0.1:8094", "/admin/login", "http://localhost:8094/admin/login"},
		{"query is kept", "127.0.0.1:8094", "/oauth/authorize?client_id=c&state=s%26x", "http://localhost:8094/oauth/authorize?client_id=c&state=s%26x"},
		{"callback", "127.0.0.1:8094", "/oauth/olist/callback?state=a&code=b", "http://localhost:8094/oauth/olist/callback?state=a&code=b"},
		{"ipv6 loopback", "[::1]:8094", "/admin", "http://localhost:8094/admin"},
		{"other port", "127.0.0.1:9000", "/admin", "http://localhost:8094/admin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(h, http.MethodGet, tc.host, tc.target)
			if rec.Code != http.StatusTemporaryRedirect {
				t.Fatalf("status = %d, want 307", rec.Code)
			}
			if got := rec.Header().Get("Location"); got != tc.want {
				t.Fatalf("Location = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestCanonicalLoopbackHostLeavesTheRestAlone covers everything that must not be
// redirected, because moving it would break a client or open a new problem.
func TestCanonicalLoopbackHostLeavesTheRestAlone(t *testing.T) {
	h := canonicalLoopbackHost(okHandler(), "http://localhost:8094")
	cases := []struct {
		name, method, host, target string
	}{
		{"already canonical", http.MethodGet, "localhost:8094", "/admin"},
		{"canonical, different case", http.MethodGet, "LOCALHOST:8094", "/admin"},
		{"mcp endpoint", http.MethodPost, "127.0.0.1:8094", "/mcp"},
		{"mcp get", http.MethodGet, "127.0.0.1:8094", "/mcp"},
		{"token endpoint", http.MethodPost, "127.0.0.1:8094", "/oauth/token"},
		{"registration", http.MethodPost, "127.0.0.1:8094", "/oauth/register"},
		{"discovery", http.MethodGet, "127.0.0.1:8094", "/.well-known/oauth-authorization-server"},
		{"a form post is never rewritten", http.MethodPost, "127.0.0.1:8094", "/admin/connect"},
		{"a login post is never rewritten", http.MethodPost, "127.0.0.1:8094", "/admin/login"},
		{"not under admin", http.MethodGet, "127.0.0.1:8094", "/administrator"},
		{"a public host is not ours to move", http.MethodGet, "evil.example.com", "/admin"},
		{"a lookalike host is not loopback", http.MethodGet, "localhost.evil.example.com:8094", "/admin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(h, tc.method, tc.host, tc.target)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d (Location %q), want it passed through", rec.Code, rec.Header().Get("Location"))
			}
		})
	}
}

// TestCanonicalLoopbackHostOnlyAppliesToLoopbackHTTP keeps the behaviour out of a
// real deployment, where public_url is https and the host is a real name.
func TestCanonicalLoopbackHostOnlyAppliesToLoopbackHTTP(t *testing.T) {
	for _, publicURL := range []string{
		"https://olist.example.com",
		"https://localhost:8443",
		"http://10.0.0.5:8094",
		"",
		"://bad",
	} {
		h := canonicalLoopbackHost(okHandler(), publicURL)
		rec := request(h, http.MethodGet, "127.0.0.1:8094", "/admin")
		if rec.Code != http.StatusOK {
			t.Fatalf("public_url %q redirected: %d %q", publicURL, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// TestCanonicalLoopbackHostNeverRedirectsOffMachine proves the target can only
// be public_url: whatever the request carries, the redirect stays on the host
// the operator configured.
func TestCanonicalLoopbackHostNeverRedirectsOffMachine(t *testing.T) {
	h := canonicalLoopbackHost(okHandler(), "http://localhost:8094")
	for _, target := range []string{
		"/admin//evil.example.com",
		"/admin/%2f%2fevil.example.com",
		"/admin?next=https://evil.example.com",
		"/admin/\\evil.example.com",
	} {
		rec := request(h, http.MethodGet, "127.0.0.1:8094", target)
		if rec.Code != http.StatusTemporaryRedirect {
			continue
		}
		loc := rec.Header().Get("Location")
		if len(loc) < len("http://localhost:8094/") || loc[:len("http://localhost:8094/")] != "http://localhost:8094/" {
			t.Fatalf("target %q redirected to %q, which is not the configured host", target, loc)
		}
	}
}
