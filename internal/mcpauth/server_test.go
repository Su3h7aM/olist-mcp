package mcpauth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/su3h7am/olist-mcp/internal/authrequests"
	"github.com/su3h7am/olist-mcp/internal/clientregistry"
	"github.com/su3h7am/olist-mcp/internal/grants"
	"github.com/su3h7am/olist-mcp/internal/refreshtokens"
	_ "modernc.org/sqlite"
)

const (
	testOrigin   = "https://olist.example.com"
	testResource = "https://olist.example.com/mcp"
	testOwner    = "owner"
)

// harness builds the real stack described in the task.
type harness struct {
	t          *testing.T
	db         *sql.DB
	clients    *clientregistry.Registry
	requests   *authrequests.Store
	grantStore *grants.Store
	refresh    *refreshtokens.Store
	srv        *Server
	mux        *http.ServeMux
}

func newHarness(t *testing.T, accounts []string) *harness {
	return newHarnessAt(t, accounts, testOrigin)
}

// newHarnessAt builds the same stack for an explicit public origin, so a
// loopback http origin can be exercised as well as the public https one.
func newHarnessAt(t *testing.T, accounts []string, origin string) *harness {
	t.Helper()
	resource := origin + "/mcp"
	ctx := context.Background()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "control.db"))
	if err != nil {
		t.Fatalf("open control db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	regPath := filepath.Join(dir, "clients.db") // TempDir is absolute.
	reg, err := clientregistry.Open(ctx, regPath)
	if err != nil {
		t.Fatalf("open registry: %v", err)
	}
	t.Cleanup(func() { _ = reg.Close() })
	reqs, err := authrequests.Open(ctx, db)
	if err != nil {
		t.Fatalf("open authrequests: %v", err)
	}
	gs, err := grants.Open(ctx, db, resource)
	if err != nil {
		t.Fatalf("open grants: %v", err)
	}
	rs, err := refreshtokens.Open(ctx, db)
	if err != nil {
		t.Fatalf("open refresh: %v", err)
	}
	accts := append([]string(nil), accounts...)
	srv, err := New(Config{
		PublicURL: origin,
		Clients:   reg,
		Requests:  reqs,
		Grants:    gs,
		Refresh:   rs,
		Accounts:  func() []string { return append([]string(nil), accts...) },
	})
	if err != nil {
		t.Fatalf("New server: %v", err)
	}
	mux := http.NewServeMux()
	srv.Register(mux, testOwnerResolver)
	return &harness{t: t, db: db, clients: reg, requests: reqs, grantStore: gs, refresh: rs, srv: srv, mux: mux}
}

func defaultHarness(t *testing.T) *harness {
	return newHarness(t, []string{"acc-a", "acc-b"})
}

func testOwnerResolver(r *http.Request) (string, error) {
	if r.Header.Get("X-Test-Owner") == "yes" {
		return testOwner, nil
	}
	return "", errors.New("not signed in")
}

func pkcePair(verifier string) (challenge string) {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

const testVerifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"

func testChallenge() string { return pkcePair(testVerifier) }

func mustRegisterApproved(t *testing.T, h *harness, id string, redirects []string) {
	t.Helper()
	ctx := context.Background()
	if _, err := h.clients.Create(ctx, id, redirects); err != nil {
		t.Fatalf("register client %s: %v", id, err)
	}
	if err := h.clients.Approve(ctx, id); err != nil {
		t.Fatalf("approve client %s: %v", id, err)
	}
}

func authorizeURL(params map[string]string) string {
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	return "/oauth/authorize?" + q.Encode()
}

func doServe(h *harness, req *httptest.ResponseRecorder, r *http.Request) *httptest.ResponseRecorder {
	h.mux.ServeHTTP(req, r)
	return req
}

func doGet(h *harness, target string, authed bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	if authed {
		req.Header.Set("X-Test-Owner", "yes")
	}
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func doPostForm(h *harness, target string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func decodeJSON(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("decode JSON %q: %v", rec.Body.String(), err)
	}
	return m
}

func assertNoLeak(t *testing.T, body string) {
	t.Helper()
	lower := strings.ToLower(body)
	for _, bad := range []string{"sqlite", "sql:", "syntax error", "constraint failed", "driver", "goroutine", "stack trace", ".go:"} {
		if strings.Contains(lower, strings.ToLower(bad)) {
			t.Fatalf("error body leaks internals (contains %q): %q", bad, body)
		}
	}
	// Must be a standard error pair.
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		// Authorize redirect errors are in Location, not body; plain 400s are
		// text. Only enforce JSON shape for JSON error bodies.
		return
	}
	if _, ok := m["error"]; !ok {
		t.Fatalf("JSON error body missing error key: %q", body)
	}
}

func assertNoLeakJSON(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assertNoLeak(t, rec.Body.String())
}

// authorizeApprovedCode runs authorize (authed) then Approve and returns requestID and code.
func authorizeApprovedCode(t *testing.T, h *harness, clientID, redirect, scope, resource, state, verifier string, accounts []string) (requestID, code string) {
	t.Helper()
	challenge := pkcePair(verifier)
	params := map[string]string{
		"response_type":         "code",
		"client_id":             clientID,
		"redirect_uri":          redirect,
		"state":                 state,
		"code_challenge":        challenge,
		"code_challenge_method": "S256",
	}
	if scope != "" {
		params["scope"] = scope
	}
	if resource != "" {
		params["resource"] = resource
	}
	rec := doGet(h, authorizeURL(params), true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("authorize happy: got %d body %q loc %q", rec.Code, rec.Body.String(), rec.Header().Get("Location"))
	}
	loc := rec.Header().Get("Location")
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatalf("parse consent location: %v", err)
	}
	requestID = u.Query().Get("id")
	if requestID == "" {
		t.Fatalf("empty consent id in %q", loc)
	}
	code, err = h.requests.Approve(context.Background(), requestID, testOwner, accounts)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	return requestID, code
}

func exchangeCode(t *testing.T, h *harness, code, clientID, redirect, verifier string) *httptest.ResponseRecorder {
	t.Helper()
	return doPostForm(h, "/oauth/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {clientID},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	})
}

// ---------------------------------------------------------------------------
// 1. Metadata
// ---------------------------------------------------------------------------

func TestMetadataAuthorizationServer(t *testing.T) {
	h := defaultHarness(t)
	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/openid-configuration"} {
		rec := doGet(h, path, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d", path, rec.Code)
		}
		m := decodeJSON(t, rec)
		if m["issuer"] != testOrigin {
			t.Fatalf("%s: issuer = %v want %s", path, m["issuer"], testOrigin)
		}
		cc, _ := m["code_challenge_methods_supported"].([]any)
		if len(cc) != 1 || cc[0] != "S256" {
			t.Fatalf("%s: code_challenge_methods_supported = %v", path, m["code_challenge_methods_supported"])
		}
		if m["registration_endpoint"] != testOrigin+"/oauth/register" {
			t.Fatalf("%s: registration_endpoint = %v", path, m["registration_endpoint"])
		}
		tam, _ := m["token_endpoint_auth_methods_supported"].([]any)
		if len(tam) != 1 || tam[0] != "none" {
			t.Fatalf("%s: token_endpoint_auth_methods_supported = %v", path, tam)
		}
		scopes, _ := m["scopes_supported"].([]any)
		got := map[string]bool{}
		for _, s := range scopes {
			got[fmt.Sprint(s)] = true
		}
		if !got[ScopeRead] || !got[ScopeWrite] || len(scopes) != 2 {
			t.Fatalf("%s: scopes_supported = %v", path, scopes)
		}
	}
}

func TestMetadataProtectedResource(t *testing.T) {
	h := defaultHarness(t)
	for _, path := range []string{"/.well-known/oauth-protected-resource", "/.well-known/oauth-protected-resource/mcp"} {
		rec := doGet(h, path, false)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: got %d", path, rec.Code)
		}
		m := decodeJSON(t, rec)
		if m["resource"] != testResource {
			t.Fatalf("%s: resource = %v want %s", path, m["resource"], testResource)
		}
		as, _ := m["authorization_servers"].([]any)
		if len(as) != 1 || as[0] != testOrigin {
			t.Fatalf("%s: authorization_servers = %v", path, as)
		}
	}
}

func TestMetadataMethodNotAllowed(t *testing.T) {
	h := defaultHarness(t)
	paths := []string{
		"/.well-known/oauth-authorization-server",
		"/.well-known/openid-configuration",
		"/.well-known/oauth-protected-resource",
		"/.well-known/oauth-protected-resource/mcp",
	}
	for _, path := range paths {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s POST: got %d want 405", path, rec.Code)
		}
		if rec.Header().Get("Allow") == "" {
			t.Fatalf("%s POST: missing Allow header", path)
		}
	}
}

// ---------------------------------------------------------------------------
// 2-4. Authorize rejects
// ---------------------------------------------------------------------------

func baseAuthorizeParams(clientID, redirect string) map[string]string {
	return map[string]string{
		"response_type":         "code",
		"client_id":             clientID,
		"redirect_uri":          redirect,
		"state":                 "s1",
		"code_challenge":        testChallenge(),
		"code_challenge_method": "S256",
		"scope":                 "olist:read",
		"resource":              testResource,
	}
}

func TestAuthorizeRejectsUnknownClient(t *testing.T) {
	h := defaultHarness(t)
	rec := doGet(h, authorizeURL(baseAuthorizeParams("no-such-client", "https://client.example.com/cb")), true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d want 400", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("must not redirect, got Location %q", loc)
	}
	assertNoLeak(t, rec.Body.String())
}

// TestAuthorizeAdmitsNewlyRegisteredClient records the intended gate: a client
// becomes approved only when the owner approves one of its authorization
// requests, so registration alone must not admit it, yet the authorize endpoint
// cannot require approval up front or no client could ever be approved. What
// gates access is therefore the owner sign-in plus consent: an anonymous caller
// is sent to the login page, and the token endpoint still refuses a client that
// no consent ever approved.
func TestAuthorizeAdmitsNewlyRegisteredClient(t *testing.T) {
	h := defaultHarness(t)
	ctx := context.Background()
	if _, err := h.clients.Create(ctx, "pending-client", []string{"https://client.example.com/cb"}); err != nil {
		t.Fatal(err)
	}
	rec := doGet(h, authorizeURL(baseAuthorizeParams("pending-client", "https://client.example.com/cb")), true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("authenticated authorize got %d want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/admin/consent?id=") {
		t.Fatalf("Location = %q", loc)
	}

	// Anonymous callers never reach consent.
	anon := doGet(h, authorizeURL(baseAuthorizeParams("pending-client", "https://client.example.com/cb")), false)
	if anon.Code != http.StatusSeeOther || !strings.HasPrefix(anon.Header().Get("Location"), "/admin/login?") {
		t.Fatalf("anonymous authorize = %d %q", anon.Code, anon.Header().Get("Location"))
	}
}

func TestAuthorizeRejectsUnregisteredRedirect(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "c1", []string{"https://client.example.com/cb"})
	p := baseAuthorizeParams("c1", "https://evil.example.com/cb")
	rec := doGet(h, authorizeURL(p), true)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d want 400", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "" {
		t.Fatalf("open-redirect guard: Location must be absent, got %q", loc)
	}
	assertNoLeak(t, rec.Body.String())
}

// ---------------------------------------------------------------------------
// 5. PKCE
// ---------------------------------------------------------------------------

func TestAuthorizeRequiresPKCES256(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "pkce-client", []string{"https://client.example.com/cb"})
	cases := map[string]map[string]string{
		"missing challenge": {
			"response_type": "code", "client_id": "pkce-client",
			"redirect_uri": "https://client.example.com/cb", "state": "st-keep",
			"code_challenge_method": "S256",
		},
		"plain method": {
			"response_type": "code", "client_id": "pkce-client",
			"redirect_uri": "https://client.example.com/cb", "state": "st-keep",
			"code_challenge": "abc", "code_challenge_method": "plain",
		},
		"absent method": {
			"response_type": "code", "client_id": "pkce-client",
			"redirect_uri": "https://client.example.com/cb", "state": "st-keep",
			"code_challenge": testChallenge(),
		},
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			rec := doGet(h, authorizeURL(params), true)
			if rec.Code != http.StatusFound && rec.Code != http.StatusSeeOther {
				t.Fatalf("got %d want redirect, body %q", rec.Code, rec.Body.String())
			}
			loc := rec.Header().Get("Location")
			if loc == "" {
				t.Fatal("missing Location")
			}
			u, err := url.Parse(loc)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(loc, "https://client.example.com/cb") {
				t.Fatalf("redirect must go to registered URI, got %q", loc)
			}
			q := u.Query()
			if q.Get("error") != "invalid_request" {
				t.Fatalf("error = %q want invalid_request (loc %q)", q.Get("error"), loc)
			}
			if q.Get("state") != "st-keep" {
				t.Fatalf("state not preserved: %q", loc)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 6. Scope and resource
// ---------------------------------------------------------------------------

func TestAuthorizeScopeAndResource(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "scope-client", []string{"https://client.example.com/cb"})
	mk := func(scope, resource string) map[string]string {
		p := baseAuthorizeParams("scope-client", "https://client.example.com/cb")
		p["state"] = "sx"
		if scope == "" {
			delete(p, "scope")
		} else {
			p["scope"] = scope
		}
		if resource == "" {
			delete(p, "resource")
		} else {
			p["resource"] = resource
		}
		return p
	}
	// Unsupported scope -> invalid_scope redirect.
	rec := doGet(h, authorizeURL(mk("olist:admin", testResource)), true)
	if loc := rec.Header().Get("Location"); loc == "" {
		t.Fatalf("unsupported scope: expected redirect, got %d", rec.Code)
	} else {
		u, _ := url.Parse(loc)
		if u.Query().Get("error") != "invalid_scope" {
			t.Fatalf("unsupported scope: error = %q loc %q", u.Query().Get("error"), loc)
		}
	}
	// Mismatched resource -> invalid_target.
	rec = doGet(h, authorizeURL(mk("olist:read", "https://other.example.com/mcp")), true)
	if loc := rec.Header().Get("Location"); loc == "" {
		t.Fatalf("mismatched resource: expected redirect, got %d", rec.Code)
	} else {
		u, _ := url.Parse(loc)
		if u.Query().Get("error") != "invalid_target" {
			t.Fatalf("mismatched resource: error = %q loc %q", u.Query().Get("error"), loc)
		}
	}
	// Absent resource accepted: authed -> consent; unauth -> login.
	rec = doGet(h, authorizeURL(mk("olist:read", "")), true)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/admin/consent") {
		t.Fatalf("absent resource: got %d loc %q", rec.Code, rec.Header().Get("Location"))
	}
	// Exactly matching accepted.
	rec = doGet(h, authorizeURL(mk("olist:read", testResource)), true)
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/admin/consent") {
		t.Fatalf("matching resource: got %d loc %q", rec.Code, rec.Header().Get("Location"))
	}
}

// ---------------------------------------------------------------------------
// 7-8. Login redirect + happy path
// ---------------------------------------------------------------------------

func TestAuthorizeUnauthenticatedRedirectsToLogin(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "login-client", []string{"https://client.example.com/cb"})
	rec := doGet(h, authorizeURL(baseAuthorizeParams("login-client", "https://client.example.com/cb")), false)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("got %d want 303", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/admin/login?") {
		t.Fatalf("Location = %q want /admin/login?...", loc)
	}
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	next := u.Query().Get("next")
	if !strings.HasPrefix(next, "/oauth/authorize?") {
		t.Fatalf("next = %q want authorize path+query", next)
	}
	nq, err := url.ParseQuery(strings.TrimPrefix(next, "/oauth/authorize?"))
	if err != nil {
		t.Fatal(err)
	}
	if nq.Get("client_id") != "login-client" {
		t.Fatalf("next missing client_id: %q", next)
	}
}

func TestAuthorizeAuthenticatedConsent(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "happy-client", []string{"https://client.example.com/cb"})
	rec := doGet(h, authorizeURL(baseAuthorizeParams("happy-client", "https://client.example.com/cb")), true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("got %d body %q", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	u, err := url.Parse(loc)
	if err != nil {
		t.Fatal(err)
	}
	if u.Path != "/admin/consent" {
		t.Fatalf("Location path = %q", loc)
	}
	id := u.Query().Get("id")
	if id == "" {
		t.Fatalf("empty id in %q", loc)
	}
	got, err := h.requests.Describe(context.Background(), id)
	if err != nil {
		t.Fatalf("Describe: %v", err)
	}
	if got.ClientID != "happy-client" {
		t.Fatalf("Describe client = %q", got.ClientID)
	}
}

// TestAuthorizeLoopbackHTTPOrigin covers the local trial: the server accepts an
// http origin on a loopback host, so authorization must not fail while the
// request is recorded. The resource URL carries the same http origin.
func TestAuthorizeLoopbackHTTPOrigin(t *testing.T) {
	h := newHarnessAt(t, []string{"acc-a"}, "http://localhost:8095")
	mustRegisterApproved(t, h, "loop-client", []string{"https://client.example.com/cb"})
	params := baseAuthorizeParams("loop-client", "https://client.example.com/cb")
	params["resource"] = "http://localhost:8095/mcp"
	rec := doGet(h, authorizeURL(params), true)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("got %d body %q", rec.Code, rec.Body.String())
	}
	loc := rec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/admin/consent?id=") {
		t.Fatalf("Location = %q", loc)
	}
	if _, err := h.requests.Describe(context.Background(), strings.TrimPrefix(loc, "/admin/consent?id=")); err != nil {
		t.Fatalf("Describe: %v", err)
	}
}

// ---------------------------------------------------------------------------
// 9. Code exchange happy path
// ---------------------------------------------------------------------------

func TestTokenCodeExchangeHappyPath(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "tok-client", []string{"https://client.example.com/cb"})
	_, code := authorizeApprovedCode(t, h, "tok-client", "https://client.example.com/cb", "olist:read olist:write", testResource, "s", testVerifier, []string{"acc-a", "acc-b"})
	rec := exchangeCode(t, h, code, "tok-client", "https://client.example.com/cb", testVerifier)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d body %q", rec.Code, rec.Body.String())
	}
	var body struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
		Scope        string `json:"scope"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.AccessToken) != 43 {
		t.Fatalf("access_token len = %d want 43 (%q)", len(body.AccessToken), body.AccessToken)
	}
	if _, err := base64.RawURLEncoding.DecodeString(body.AccessToken); err != nil {
		t.Fatalf("access_token not base64url: %v", err)
	}
	if body.TokenType != "Bearer" {
		t.Fatalf("token_type = %q", body.TokenType)
	}
	if body.ExpiresIn != 1800 {
		t.Fatalf("expires_in = %d want 1800", body.ExpiresIn)
	}
	if body.RefreshToken == "" {
		t.Fatal("missing refresh_token")
	}
	info, err := h.grantStore.Verify(context.Background(), body.AccessToken, nil)
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	accts, _ := info.Extra["accounts"].([]string)
	if len(accts) != 2 || accts[0] != "acc-a" || accts[1] != "acc-b" {
		t.Fatalf("accounts = %v", info.Extra["accounts"])
	}
}

// ---------------------------------------------------------------------------
// 10. Code exchange failures
// ---------------------------------------------------------------------------

func TestTokenCodeExchangeFailures(t *testing.T) {
	newSetup := func(t *testing.T) (*harness, string) {
		h := defaultHarness(t)
		mustRegisterApproved(t, h, "e-client", []string{"https://client.example.com/cb"})
		mustRegisterApproved(t, h, "other-client", []string{"https://client.example.com/cb"})
		_, code := authorizeApprovedCode(t, h, "e-client", "https://client.example.com/cb", "olist:read", testResource, "s", testVerifier, []string{"acc-a"})
		return h, code
	}
	t.Run("wrong verifier", func(t *testing.T) {
		h, code := newSetup(t)
		wrong := "eBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
		rec := exchangeCode(t, h, code, "e-client", "https://client.example.com/cb", wrong)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("got %d", rec.Code)
		}
		m := decodeJSON(t, rec)
		if m["error"] != "invalid_grant" {
			t.Fatalf("error = %v", m)
		}
		assertNoLeakJSON(t, rec)
	})
	t.Run("replayed code", func(t *testing.T) {
		h, code := newSetup(t)
		first := exchangeCode(t, h, code, "e-client", "https://client.example.com/cb", testVerifier)
		if first.Code != http.StatusOK {
			t.Fatalf("first exchange got %d %q", first.Code, first.Body.String())
		}
		second := exchangeCode(t, h, code, "e-client", "https://client.example.com/cb", testVerifier)
		if second.Code == http.StatusOK {
			t.Fatal("replay succeeded, want failure")
		}
		m := decodeJSON(t, second)
		if m["error"] != "invalid_grant" {
			t.Fatalf("error = %v", m)
		}
		assertNoLeakJSON(t, second)
	})
	t.Run("different client", func(t *testing.T) {
		h, code := newSetup(t)
		rec := exchangeCode(t, h, code, "other-client", "https://client.example.com/cb", testVerifier)
		if rec.Code == http.StatusOK {
			t.Fatal("different client succeeded")
		}
		m := decodeJSON(t, rec)
		if m["error"] != "invalid_grant" {
			t.Fatalf("error = %v", m)
		}
		assertNoLeakJSON(t, rec)
	})
	t.Run("unknown code", func(t *testing.T) {
		h, _ := newSetup(t)
		rec := exchangeCode(t, h, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "e-client", "https://client.example.com/cb", testVerifier)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("got %d", rec.Code)
		}
		m := decodeJSON(t, rec)
		if m["error"] != "invalid_grant" {
			t.Fatalf("error = %v", m)
		}
		assertNoLeakJSON(t, rec)
	})
	t.Run("wrong redirect", func(t *testing.T) {
		h := defaultHarness(t)
		mustRegisterApproved(t, h, "r-client", []string{"https://client.example.com/cb", "https://client.example.com/other"})
		_, code := authorizeApprovedCode(t, h, "r-client", "https://client.example.com/cb", "olist:read", testResource, "s", testVerifier, []string{"acc-a"})
		rec := exchangeCode(t, h, code, "r-client", "https://client.example.com/other", testVerifier)
		if rec.Code == http.StatusOK {
			t.Fatal("wrong redirect succeeded")
		}
		m := decodeJSON(t, rec)
		if m["error"] == nil {
			t.Fatalf("missing error: %q", rec.Body.String())
		}
		assertNoLeakJSON(t, rec)
	})
}

// ---------------------------------------------------------------------------
// 11. Refresh rotation
// ---------------------------------------------------------------------------

func TestTokenRefreshRotationAndReuse(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "ref-client", []string{"https://client.example.com/cb"})
	_, code := authorizeApprovedCode(t, h, "ref-client", "https://client.example.com/cb", "olist:read", testResource, "s", testVerifier, []string{"acc-a"})
	rec := exchangeCode(t, h, code, "ref-client", "https://client.example.com/cb", testVerifier)
	var first map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	r0, _ := first["refresh_token"].(string)
	if r0 == "" {
		t.Fatal("no refresh token")
	}
	// Rotate.
	rec2 := doPostForm(h, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r0}, "client_id": {"ref-client"}})
	if rec2.Code != http.StatusOK {
		t.Fatalf("rotate got %d %q", rec2.Code, rec2.Body.String())
	}
	var second map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	r1, _ := second["refresh_token"].(string)
	a1, _ := second["access_token"].(string)
	if r1 == "" || a1 == "" {
		t.Fatalf("missing tokens: %q", rec2.Body.String())
	}
	if r1 == r0 {
		t.Fatal("refresh token did not rotate")
	}
	// Reuse OLD -> invalid_grant mentioning reuse.
	rec3 := doPostForm(h, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r0}, "client_id": {"ref-client"}})
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("reuse got %d want 400", rec3.Code)
	}
	m3 := decodeJSON(t, rec3)
	if m3["error"] != "invalid_grant" {
		t.Fatalf("reuse error = %v", m3)
	}
	if desc, _ := m3["error_description"].(string); !strings.Contains(strings.ToLower(desc), "reuse") {
		t.Fatalf("reuse description must mention reuse: %v", m3)
	}
	assertNoLeakJSON(t, rec3)
	// Family revoked: NEW also fails afterwards.
	rec4 := doPostForm(h, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r1}, "client_id": {"ref-client"}})
	if rec4.Code == http.StatusOK {
		t.Fatal("new refresh still works after reuse, want failure")
	}
	m4 := decodeJSON(t, rec4)
	if m4["error"] != "invalid_grant" {
		t.Fatalf("new-after-reuse error = %v", m4)
	}
	assertNoLeakJSON(t, rec4)
}

// ---------------------------------------------------------------------------
// 12. Refresh wrong client
// ---------------------------------------------------------------------------

func TestTokenRefreshWrongClientRevokesFamily(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "a-client", []string{"https://client.example.com/cb"})
	mustRegisterApproved(t, h, "b-client", []string{"https://client.example.com/cb"})
	_, code := authorizeApprovedCode(t, h, "a-client", "https://client.example.com/cb", "olist:read", testResource, "s", testVerifier, []string{"acc-a"})
	rec := exchangeCode(t, h, code, "a-client", "https://client.example.com/cb", testVerifier)
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	r0 := m["refresh_token"].(string)
	// Successful rotation to get newest R1.
	rec1 := doPostForm(h, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r0}, "client_id": {"a-client"}})
	if rec1.Code != http.StatusOK {
		t.Fatalf("rotate got %d %q", rec1.Code, rec1.Body.String())
	}
	var m1 map[string]any
	if err := json.Unmarshal(rec1.Body.Bytes(), &m1); err != nil {
		t.Fatal(err)
	}
	r1 := m1["refresh_token"].(string)
	// Wrong client uses newest R1.
	recBad := doPostForm(h, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r1}, "client_id": {"b-client"}})
	if recBad.Code != http.StatusBadRequest {
		t.Fatalf("wrong client got %d want 400", recBad.Code)
	}
	mb := decodeJSON(t, recBad)
	if mb["error"] != "invalid_grant" {
		t.Fatalf("error = %v", mb)
	}
	assertNoLeakJSON(t, recBad)
	// Newest R1 no longer works (reuse now fails since family revoked).
	recAgain := doPostForm(h, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {r1}, "client_id": {"a-client"}})
	if recAgain.Code == http.StatusOK {
		t.Fatal("newest refresh still works after wrong-client use")
	}
	assertNoLeakJSON(t, recAgain)
}

// ---------------------------------------------------------------------------
// 13. Refresh refused when account removed
// ---------------------------------------------------------------------------

func TestTokenRefreshAccountRemoved(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "acct-client", []string{"https://client.example.com/cb"})
	ctx := context.Background()
	raw, _, err := h.refresh.Issue(ctx, refreshtokens.Session{
		ClientID: "acct-client",
		Owner:    testOwner,
		Accounts: []string{"acc-a", "acc-b"},
		Scopes:   []string{ScopeRead},
		Audience: testResource,
	}, 24*3600*1e9)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}
	// Second server with only acc-a, sharing the same stores.
	srv2, err := New(Config{
		PublicURL: testOrigin,
		Clients:   h.clients,
		Requests:  h.requests,
		Grants:    h.grantStore,
		Refresh:   h.refresh,
		Accounts:  func() []string { return []string{"acc-a"} },
	})
	if err != nil {
		t.Fatal(err)
	}
	mux2 := http.NewServeMux()
	srv2.Register(mux2, testOwnerResolver)
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {raw}, "client_id": {"acct-client"}}
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	mux2.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d body %q", rec.Code, rec.Body.String())
	}
	m := decodeJSON(t, rec)
	if m["error"] != "invalid_grant" {
		t.Fatalf("error = %v", m)
	}
	assertNoLeakJSON(t, rec)
}

// ---------------------------------------------------------------------------
// 14. Grant validation
// ---------------------------------------------------------------------------

func TestTokenGrantValidation(t *testing.T) {
	h := defaultHarness(t)
	t.Run("unsupported grant", func(t *testing.T) {
		rec := doPostForm(h, "/oauth/token", url.Values{"grant_type": {"client_credentials"}})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("got %d", rec.Code)
		}
		m := decodeJSON(t, rec)
		if m["error"] != "unsupported_grant_type" {
			t.Fatalf("error = %v", m)
		}
		assertNoLeakJSON(t, rec)
	})
	t.Run("wrong method", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/oauth/token", nil)
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("got %d want 405", rec.Code)
		}
		if rec.Header().Get("Allow") != http.MethodPost {
			t.Fatalf("Allow = %q want POST", rec.Header().Get("Allow"))
		}
	})
	t.Run("wrong content type", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(`{"grant_type":"refresh_token"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("got %d", rec.Code)
		}
		m := decodeJSON(t, rec)
		if m["error"] != "invalid_request" {
			t.Fatalf("error = %v", m)
		}
		assertNoLeakJSON(t, rec)
	})
	t.Run("oversized body", func(t *testing.T) {
		big := strings.Repeat("a", (8<<10)+1024)
		form := url.Values{"grant_type": {"refresh_token"}, "x": {big}}
		req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest && rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("got %d want 400/413", rec.Code)
		}
		assertNoLeak(t, rec.Body.String())
	})
}

// ---------------------------------------------------------------------------
// 15. Never leak (sweeps error cases)
// ---------------------------------------------------------------------------

func TestTokenErrorResponsesNeverLeak(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "leak-client", []string{"https://client.example.com/cb"})
	recs := []*httptest.ResponseRecorder{}
	// Unknown client authorize (plain 400).
	recs = append(recs, doGet(h, authorizeURL(baseAuthorizeParams("ghost", "https://client.example.com/cb")), true))
	// Token unknown code.
	recs = append(recs, exchangeCode(t, h, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "leak-client", "https://client.example.com/cb", testVerifier))
	// Token unsupported grant.
	recs = append(recs, doPostForm(h, "/oauth/token", url.Values{"grant_type": {"nope"}}))
	// Revoke malformed (still 200, skip leak) + token JSON body.
	req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	recs = append(recs, rec)
	for i, r := range recs {
		assertNoLeak(t, r.Body.String())
		_ = i
	}
}

// ---------------------------------------------------------------------------
// 16. Revoke
// ---------------------------------------------------------------------------

func TestRevoke(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "rev-client", []string{"https://client.example.com/cb"})
	_, code := authorizeApprovedCode(t, h, "rev-client", "https://client.example.com/cb", "olist:read", testResource, "s", testVerifier, []string{"acc-a"})
	rec := exchangeCode(t, h, code, "rev-client", "https://client.example.com/cb", testVerifier)
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	rt := m["refresh_token"].(string)
	// Valid revoke -> 200 and token stops working.
	recRev := doPostForm(h, "/oauth/revoke", url.Values{"token": {rt}})
	if recRev.Code != http.StatusOK {
		t.Fatalf("revoke got %d", recRev.Code)
	}
	recUse := doPostForm(h, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}, "client_id": {"rev-client"}})
	if recUse.Code == http.StatusOK {
		t.Fatal("revoked token still works")
	}
	// Unknown token -> 200.
	recUnknown := doPostForm(h, "/oauth/revoke", url.Values{"token": {"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}})
	if recUnknown.Code != http.StatusOK {
		t.Fatalf("unknown revoke got %d", recUnknown.Code)
	}
	// Wrong method -> 405.
	req := httptest.NewRequest(http.MethodGet, "/oauth/revoke", nil)
	r := httptest.NewRecorder()
	h.mux.ServeHTTP(r, req)
	if r.Code != http.StatusMethodNotAllowed {
		t.Fatalf("got %d want 405", r.Code)
	}
	if r.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("Allow = %q", r.Header().Get("Allow"))
	}
}

// ---------------------------------------------------------------------------
// 17. Scope narrowing
// ---------------------------------------------------------------------------

func TestScopeNarrowing(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "narrow-client", []string{"https://client.example.com/cb"})
	// Read-only.
	_, code := authorizeApprovedCode(t, h, "narrow-client", "https://client.example.com/cb", "olist:read", testResource, "s", testVerifier, []string{"acc-a"})
	rec := exchangeCode(t, h, code, "narrow-client", "https://client.example.com/cb", testVerifier)
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	at := m["access_token"].(string)
	info, err := h.grantStore.Verify(context.Background(), at, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Scopes) != 1 || info.Scopes[0] != ScopeRead {
		t.Fatalf("scopes = %v want [olist:read]", info.Scopes)
	}
	// No scope -> default read.
	_, code2 := authorizeApprovedCode(t, h, "narrow-client", "https://client.example.com/cb", "", testResource, "s2", testVerifier, []string{"acc-a"})
	rec2 := exchangeCode(t, h, code2, "narrow-client", "https://client.example.com/cb", testVerifier)
	var m2 map[string]any
	if err := json.Unmarshal(rec2.Body.Bytes(), &m2); err != nil {
		t.Fatal(err)
	}
	at2 := m2["access_token"].(string)
	info2, err := h.grantStore.Verify(context.Background(), at2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(info2.Scopes) != 1 || info2.Scopes[0] != ScopeRead {
		t.Fatalf("default scopes = %v want [olist:read]", info2.Scopes)
	}
}

// ---------------------------------------------------------------------------
// 18. Concurrent exchange
// ---------------------------------------------------------------------------

func TestConcurrentCodeExchangeExactlyOnce(t *testing.T) {
	h := defaultHarness(t)
	mustRegisterApproved(t, h, "cc-client", []string{"https://client.example.com/cb"})
	_, code := authorizeApprovedCode(t, h, "cc-client", "https://client.example.com/cb", "olist:read", testResource, "s", testVerifier, []string{"acc-a", "acc-b"})
	const n = 8
	var wg sync.WaitGroup
	codes := make([]int, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			form := url.Values{
				"grant_type":    {"authorization_code"},
				"code":          {code},
				"client_id":     {"cc-client"},
				"redirect_uri":  {"https://client.example.com/cb"},
				"code_verifier": {testVerifier},
			}
			req := httptest.NewRequest(http.MethodPost, "/oauth/token", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			rec := httptest.NewRecorder()
			h.mux.ServeHTTP(rec, req)
			codes[idx] = rec.Code
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == http.StatusOK {
			ok++
		}
		assertNoLeak(t, fmt.Sprint(c))
	}
	if ok != 1 {
		t.Fatalf("exactly one exchange must succeed, got %d of %d: %v", ok, n, codes)
	}
}
