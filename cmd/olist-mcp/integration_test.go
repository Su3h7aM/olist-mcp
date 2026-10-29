package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/su3h7am/olist-mcp/internal/config"
	"github.com/su3h7am/olist-mcp/internal/runtime"
)

// testOrigin is the public origin the test configuration declares. The owner
// package compares the Origin header against it exactly, and the daemon derives
// the OAuth issuer, the token audience and the consent redirect from it.
const testOrigin = "https://olist.example.com"

// daemon is one started instance of the whole application behind a TLS test
// server, plus a browser-like client that keeps cookies and refuses redirects so
// each hop can be asserted.
type daemon struct {
	t    *testing.T
	app  *app
	srv  *httptest.Server
	jars map[string]*cookiejar.Jar
}

// startDaemon builds the real application from a real configuration and serves
// it over TLS. TLS matters: the owner session cookie uses the __Host- prefix, so
// a browser only stores it over a secure connection.
func startDaemon(t *testing.T) *daemon {
	t.Helper()
	return startDaemonWith(t, nil)
}

// startDaemonWith is startDaemon with a hook to adjust the runtime options, so a
// test can point the Olist endpoints at a local fake.
func startDaemonWith(t *testing.T, tune func(*runtime.Options)) *daemon {
	t.Helper()
	cfg := &config.Config{
		Listen:              "127.0.0.1:0",
		PublicURL:           testOrigin,
		DataDir:             t.TempDir(),
		OwnerPasswordHash:   testOwnerHash(t),
		TokenKeyFile:        testTokenKey(t),
		SyncIntervalMinutes: 1440,
		Accounts: []config.Account{{
			ID: "acc-a", DisplayName: "Loja A", ClientID: "cid-a",
			ClientSecretFile: testSecretFile(t), ReadsPerMinute: 30,
		}},
	}
	app, err := newAppWith(context.Background(), cfg, tune)
	if err != nil {
		t.Fatalf("newApp: %v", err)
	}
	srv := httptest.NewTLSServer(app.Handler())
	// An MCP session holds its connection open, so a plain Close would wait for
	// it forever. Drop the client connections first, then release the databases.
	t.Cleanup(func() {
		srv.CloseClientConnections()
		srv.Close()
		app.Close()
	})
	return &daemon{t: t, app: app, srv: srv, jars: map[string]*cookiejar.Jar{}}
}

// client returns a browser-like client for one logical user. Each name keeps its
// own cookie jar, so the owner's session never leaks into the client's requests.
func (d *daemon) client(name string) *http.Client {
	jar, ok := d.jars[name]
	if !ok {
		var err error
		jar, err = cookiejar.New(nil)
		if err != nil {
			d.t.Fatal(err)
		}
		d.jars[name] = jar
	}
	return &http.Client{
		Jar:       jar,
		Transport: d.srv.Client().Transport.(*http.Transport).Clone(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// response is one HTTP exchange with the daemon.
type response struct {
	code    int
	header  http.Header
	body    []byte
	problem string
}

// do performs one request. A non-nil body sends a JSON payload, otherwise form
// encodes fields. Every request carries the configured Origin, which the owner
// CSRF check requires for state-changing methods.
func (d *daemon) do(c *http.Client, method, path string, form url.Values, jsonBody any, headers map[string]string) response {
	d.t.Helper()
	var body io.Reader
	contentType := ""
	switch {
	case jsonBody != nil:
		raw, err := json.Marshal(jsonBody)
		if err != nil {
			d.t.Fatal(err)
		}
		body = strings.NewReader(string(raw))
		contentType = "application/json"
	case form != nil:
		body = strings.NewReader(form.Encode())
		contentType = "application/x-www-form-urlencoded"
	}
	req, err := http.NewRequest(method, d.srv.URL+path, body)
	if err != nil {
		d.t.Fatal(err)
	}
	req.Header.Set("Origin", testOrigin)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		d.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(resp.Body)
	if err != nil {
		d.t.Fatal(err)
	}
	return response{code: resp.StatusCode, header: resp.Header, body: buf}
}

// json decodes the body into a generic map.
func (r response) json(t *testing.T) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(r.body, &out); err != nil {
		t.Fatalf("decode %q: %v", string(r.body), err)
	}
	return out
}

// TestOAuthAndToolFlow drives the whole authorization surface the way a real MCP
// client and the owner's browser do: discovery, registration, sign-in, consent,
// code exchange, refresh rotation and an authorized tool call.
func TestOAuthAndToolFlow(t *testing.T) {
	d := startDaemon(t)
	anon := d.client("client")
	owner := d.client("owner")

	// Discovery: the protected resource names this server as its own issuer.
	prm := d.do(anon, http.MethodGet, "/.well-known/oauth-protected-resource", nil, nil, nil)
	if prm.code != http.StatusOK || prm.json(t)["resource"] != testOrigin+"/mcp" {
		t.Fatalf("protected resource metadata: %d %s", prm.code, prm.body)
	}
	asm := d.do(anon, http.MethodGet, "/.well-known/oauth-authorization-server", nil, nil, nil).json(t)
	if asm["issuer"] != testOrigin {
		t.Fatalf("issuer = %v", asm["issuer"])
	}
	if methods, _ := asm["code_challenge_methods_supported"].([]any); len(methods) != 1 || methods[0] != "S256" {
		t.Fatalf("PKCE methods = %v", asm["code_challenge_methods_supported"])
	}

	// An anonymous MCP request is challenged with the metadata URL.
	challenge := d.do(anon, http.MethodPost, "/mcp", nil, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{}}, nil)
	if challenge.code != http.StatusUnauthorized {
		t.Fatalf("anonymous /mcp = %d", challenge.code)
	}
	if got := challenge.header.Get("WWW-Authenticate"); !strings.Contains(got, "resource_metadata=") {
		t.Fatalf("WWW-Authenticate = %q", got)
	}

	// Dynamic registration.
	const redirectURI = "http://127.0.0.1:19876/callback"
	registered := d.do(anon, http.MethodPost, "/oauth/register", nil, map[string]any{
		"redirect_uris":              []string{redirectURI},
		"token_endpoint_auth_method": "none",
		"grant_types":                []string{"authorization_code", "refresh_token"},
	}, nil)
	clientID, _ := registered.json(t)["client_id"].(string)
	if registered.code != http.StatusCreated || len(clientID) != 43 {
		t.Fatalf("registration: %d %s", registered.code, registered.body)
	}

	// PKCE material.
	verifier := base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("v", 48)))
	sum := sha256.Sum256([]byte(verifier))
	challengeValue := base64.RawURLEncoding.EncodeToString(sum[:])
	state := "client-state-1"
	authorizeQuery := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"code_challenge":        {challengeValue},
		"code_challenge_method": {"S256"},
		"scope":                 {"olist:read olist:write"},
		"state":                 {state},
		"resource":              {testOrigin + "/mcp"},
	}
	authorizePath := "/oauth/authorize?" + authorizeQuery.Encode()

	// A redirect URI the client did not register is refused without a redirect,
	// which is what stops the endpoint being used as an open redirector.
	evilQuery := url.Values{}
	for k, v := range authorizeQuery {
		evilQuery[k] = v
	}
	evilQuery.Set("redirect_uri", "https://evil.example.com/cb")
	evil := d.do(anon, http.MethodGet, "/oauth/authorize?"+evilQuery.Encode(), nil, nil, nil)
	if evil.code != http.StatusBadRequest || evil.header.Get("Location") != "" {
		t.Fatalf("unregistered redirect: %d %q", evil.code, evil.header.Get("Location"))
	}

	// The owner must sign in before consent can be shown.
	login := d.do(owner, http.MethodGet, authorizePath, nil, nil, nil)
	if login.code != http.StatusSeeOther || !strings.HasPrefix(login.header.Get("Location"), "/admin/login?") {
		t.Fatalf("anonymous authorize: %d %q", login.code, login.header.Get("Location"))
	}
	loginLocation, err := url.Parse(login.header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	next := loginLocation.Query().Get("next")
	if !strings.HasPrefix(next, "/oauth/authorize?") {
		t.Fatalf("login next = %q", next)
	}

	// A wrong password is refused and does not start a session.
	if bad := d.do(owner, http.MethodPost, "/admin/login", url.Values{"password": {"not-the-password"}}, nil, nil); bad.code != http.StatusUnauthorized {
		t.Fatalf("wrong password = %d", bad.code)
	}
	signedIn := d.do(owner, http.MethodPost, "/admin/login", url.Values{"password": {testOwnerPassword(t)}}, nil, nil)
	if signedIn.code != http.StatusSeeOther || signedIn.header.Get("Location") != "/admin/" {
		t.Fatalf("login: %d %q", signedIn.code, signedIn.header.Get("Location"))
	}

	// The dashboard lists the account and hands out the CSRF token the consent
	// form needs.
	dashboard := d.do(owner, http.MethodGet, "/admin", nil, nil, nil)
	page := string(dashboard.body)
	if dashboard.code != http.StatusOK || !strings.Contains(page, "Loja A") {
		t.Fatalf("dashboard: %d", dashboard.code)
	}
	csrf := formValue(t, page, "csrf_token")
	if csrf == "" {
		t.Fatal("dashboard has no CSRF token")
	}

	// With a session, authorize redirects to consent.
	consentRedirect := d.do(owner, http.MethodGet, authorizePath, nil, nil, nil)
	if consentRedirect.code != http.StatusSeeOther || !strings.HasPrefix(consentRedirect.header.Get("Location"), "/admin/consent?id=") {
		t.Fatalf("authorize with session: %d %q", consentRedirect.code, consentRedirect.header.Get("Location"))
	}
	consentPath := consentRedirect.header.Get("Location")
	requestID := mustQuery(t, consentPath, "id")

	// A POST without the CSRF token must not approve anything.
	if noCSRF := d.do(owner, http.MethodPost, "/admin/consent", url.Values{
		"id": {requestID}, "action": {"approve"}, "account": {"acc-a"},
	}, nil, nil); noCSRF.code != http.StatusUnauthorized && noCSRF.header.Get("Location") != "" {
		t.Fatalf("consent without CSRF: %d %q", noCSRF.code, noCSRF.header.Get("Location"))
	}

	// Denying issues no code.
	if denied := d.do(owner, http.MethodPost, "/admin/consent", url.Values{
		"id": {requestID}, "action": {"deny"}, "csrf_token": {csrf},
	}, nil, nil); denied.code != http.StatusOK {
		t.Fatalf("deny: %d", denied.code)
	}

	// A fresh request, approved for the one account.
	consentRedirect = d.do(owner, http.MethodGet, authorizePath, nil, nil, nil)
	requestID = mustQuery(t, consentRedirect.header.Get("Location"), "id")
	approved := d.do(owner, http.MethodPost, "/admin/consent", url.Values{
		"id": {requestID}, "action": {"approve"}, "account": {"acc-a"},
		"scope": {"olist:write"}, "csrf_token": {csrf},
	}, nil, nil)
	if approved.code != http.StatusSeeOther || !strings.HasPrefix(approved.header.Get("Location"), redirectURI) {
		t.Fatalf("approve: %d %q", approved.code, approved.header.Get("Location"))
	}
	if got := mustQuery(t, approved.header.Get("Location"), "state"); got != state {
		t.Fatalf("state = %q, want %q", got, state)
	}
	authCode := mustQuery(t, approved.header.Get("Location"), "code")

	// A wrong verifier is refused and does not consume the code.
	if badPKCE := d.do(anon, http.MethodPost, "/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {authCode}, "client_id": {clientID},
		"redirect_uri": {redirectURI}, "code_verifier": {"w" + verifier[1:]},
	}, nil, nil); badPKCE.code != http.StatusBadRequest {
		t.Fatalf("wrong verifier: %d", badPKCE.code)
	}

	exchanged := d.do(anon, http.MethodPost, "/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {authCode}, "client_id": {clientID},
		"redirect_uri": {redirectURI}, "code_verifier": {verifier},
	}, nil, nil)
	tokens := exchanged.json(t)
	accessToken, _ := tokens["access_token"].(string)
	refreshToken, _ := tokens["refresh_token"].(string)
	if exchanged.code != http.StatusOK || len(accessToken) != 43 || refreshToken == "" {
		t.Fatalf("exchange: %d %s", exchanged.code, exchanged.body)
	}
	if tokens["token_type"] != "Bearer" {
		t.Fatalf("token_type = %v", tokens["token_type"])
	}

	// The code is single use.
	if replay := d.do(anon, http.MethodPost, "/oauth/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {authCode}, "client_id": {clientID},
		"redirect_uri": {redirectURI}, "code_verifier": {verifier},
	}, nil, nil); replay.code != http.StatusBadRequest {
		t.Fatalf("replayed code: %d", replay.code)
	}

	// An authorized MCP session.
	authHeaders := map[string]string{
		"Authorization": "Bearer " + accessToken,
		"Accept":        "application/json, text/event-stream",
	}
	init := d.do(anon, http.MethodPost, "/mcp", nil, map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{
			"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
			"clientInfo": map[string]any{"name": "integration", "version": "1"}}}, authHeaders)
	if init.code != http.StatusOK {
		t.Fatalf("authorized initialize: %d %s", init.code, init.body)
	}
	session := init.header.Get("Mcp-Session-Id")
	if session == "" {
		t.Fatal("no session id from initialize")
	}
	authHeaders["Mcp-Session-Id"] = session
	d.do(anon, http.MethodPost, "/mcp", nil, map[string]any{
		"jsonrpc": "2.0", "method": "notifications/initialized"}, authHeaders)

	// The tools exist and are account scoped.
	listing := sseJSON(t, d.do(anon, http.MethodPost, "/mcp", nil, map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "tools/list"}, authHeaders).body)
	listed := listing["result"].(map[string]any)["tools"].([]any)
	names := make(map[string]bool, len(listed))
	for _, tool := range listed {
		names[tool.(map[string]any)["name"].(string)] = true
	}
	for _, want := range []string{"list_records", "get_record", "sync_status"} {
		if !names[want] {
			t.Fatalf("tool %q missing from %v", want, names)
		}
	}

	// sync_status answers for the granted account.
	status := sseJSON(t, d.do(anon, http.MethodPost, "/mcp", nil, map[string]any{
		"jsonrpc": "2.0", "id": 3, "method": "tools/call",
		"params": map[string]any{"name": "sync_status", "arguments": map[string]any{
			"account": "acc-a"}}}, authHeaders).body)
	result := status["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("sync_status failed: %v", result)
	}
	structured := result["structuredContent"].(map[string]any)
	if structured["account"] != "acc-a" {
		t.Fatalf("sync_status account = %v", structured["account"])
	}
	// An account outside the grant is refused even though it exists.
	denied := sseJSON(t, d.do(anon, http.MethodPost, "/mcp", nil, map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "sync_status", "arguments": map[string]any{
			"account": "acc-b"}}}, authHeaders).body)
	if denied["result"].(map[string]any)["isError"] != true {
		t.Fatalf("ungranted account was not refused: %v", denied)
	}

	// Refresh rotates, and replaying the old token revokes the family.
	rotatedResponse := d.do(anon, http.MethodPost, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "client_id": {clientID},
	}, nil, nil)
	rotated := rotatedResponse.json(t)
	nextRefresh, _ := rotated["refresh_token"].(string)
	if rotatedResponse.code != http.StatusOK || nextRefresh == "" || nextRefresh == refreshToken {
		t.Fatalf("refresh: %d %s", rotatedResponse.code, rotatedResponse.body)
	}
	if reused := d.do(anon, http.MethodPost, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}, "client_id": {clientID},
	}, nil, nil); reused.code != http.StatusBadRequest {
		t.Fatalf("reuse: %d", reused.code)
	}
	if afterRevoke := d.do(anon, http.MethodPost, "/oauth/token", url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {nextRefresh}, "client_id": {clientID},
	}, nil, nil); afterRevoke.code != http.StatusBadRequest {
		t.Fatalf("family survived reuse: %d", afterRevoke.code)
	}

	// Token errors never include store internals.
	for _, leak := range []string{"sql", "sqlite", "no rows"} {
		if strings.Contains(strings.ToLower(string(exchanged.body)), leak) {
			t.Fatalf("token response leaked %q", leak)
		}
	}
}
