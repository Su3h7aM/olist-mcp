package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/runtime"
)

// fakeOlist stands in for the two Olist services the daemon talks to: the token
// endpoint behind accounts.tiny.com.br and the ERP API. It records what it was
// sent so a test can assert on the exact exchange, including the client secret.
type fakeOlist struct {
	mu           sync.Mutex
	tokenForms   []url.Values
	apiAuth      []string
	wantCode     string
	wantSecret   string
	wantRedirect string
	token        *httptest.Server
	api          *httptest.Server
}

func newFakeOlist(t *testing.T, code, secret, redirect string) *fakeOlist {
	t.Helper()
	f := &fakeOlist{wantCode: code, wantSecret: secret, wantRedirect: redirect}
	f.token = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.tokenForms = append(f.tokenForms, r.PostForm)
		f.mu.Unlock()
		ok := r.Method == http.MethodPost &&
			r.PostForm.Get("grant_type") == "authorization_code" &&
			r.PostForm.Get("code") == f.wantCode &&
			r.PostForm.Get("client_secret") == f.wantSecret &&
			r.PostForm.Get("redirect_uri") == f.wantRedirect
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"access-1","refresh_token":"refresh-1","expires_in":14400,"token_type":"Bearer"}`))
	}))
	f.api = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.apiAuth = append(f.apiAuth, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer access-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// An empty account: every list is complete with no items.
		_, _ = w.Write([]byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`))
	}))
	t.Cleanup(func() { f.token.Close(); f.api.Close() })
	return f
}

func (f *fakeOlist) options(o *runtime.Options) {
	// The authorization URL is only ever used as a redirect target here.
	o.OAuthAuthURL = "https://accounts.example/realms/tiny/protocol/openid-connect/auth"
	o.OAuthTokenURL = f.token.URL
	o.APIBaseURL = f.api.URL
}

// TestConnectAccountEndToEnd walks the one flow the product exists for: the owner
// presses Connect, Olist sends the browser back with a code, and the daemon turns
// that into a stored token that the next sync actually uses. It fails if the
// callback is not mounted, which is how an account could never be connected.
func TestConnectAccountEndToEnd(t *testing.T) {
	const code = "authorization-code-from-olist"
	fake := newFakeOlist(t, code, "client-secret", testOrigin+"/oauth/olist/callback")
	d := startDaemonWith(t, fake.options)
	owner := d.client("owner")
	anon := d.client("anon")

	// Run the real sync loop, as the daemon does. Its first cycle fails because
	// nothing is connected yet, and then it sleeps for the full interval (a day
	// here), which is exactly the state an operator is in when they press
	// Connect. Cancel it before the daemon is torn down: cleanups run last in,
	// first out, and Close waits for the loop.
	syncCtx, stopSync := context.WithCancel(context.Background())
	t.Cleanup(stopSync)
	d.app.StartSync(syncCtx)
	waitFor(t, "the first sync cycle to fail", func() bool {
		var failed int
		err := d.app.runtime.Replica().QueryRowContext(context.Background(), "SELECT COUNT(*) FROM sync_progress WHERE account_id = ? AND state = 'error'", "acc-a").Scan(&failed)
		return err == nil && failed > 0
	})

	// The failure must be one an operator can act on, not a database error.
	err := d.app.runtime.SyncOnce(context.Background(), "acc-a")
	if err == nil || !strings.Contains(err.Error(), "requires reauthorization") {
		t.Fatalf("sync before connecting = %v", err)
	}

	// Sign in and press Connect.
	if r := d.do(owner, http.MethodPost, "/admin/login", url.Values{"password": {testOwnerPassword(t)}}, nil, nil); r.code != http.StatusSeeOther {
		t.Fatalf("login = %d", r.code)
	}
	dash := d.do(owner, http.MethodGet, "/admin", nil, nil, nil)
	csrf := formValue(t, string(dash.body), "csrf_token")
	if dash.code != http.StatusOK || csrf == "" {
		t.Fatalf("dashboard = %d, csrf %q", dash.code, csrf)
	}
	// Before connecting the page says so, and offers Connect, not Reconnect.
	for _, want := range []string{"<p>Not connected</p>", ">Connect</button>"} {
		if !strings.Contains(string(dash.body), want) {
			t.Fatalf("dashboard before connecting lacks %q", want)
		}
	}
	connect := d.do(owner, http.MethodPost, "/admin/connect", url.Values{"account": {"acc-a"}, "csrf_token": {csrf}}, nil, nil)
	if connect.code != http.StatusSeeOther {
		t.Fatalf("connect = %d: %s", connect.code, connect.body)
	}
	location, err := url.Parse(connect.header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if location.Host != "accounts.example" {
		t.Fatalf("connect redirected to %q", location.Host)
	}
	q := location.Query()
	if q.Get("client_id") != "cid-a" || q.Get("redirect_uri") != testOrigin+"/oauth/olist/callback" || q.Get("response_type") != "code" {
		t.Fatalf("authorization request = %v", q)
	}
	state := q.Get("state")
	if state == "" {
		t.Fatal("no state in the authorization request")
	}
	callback := func(c *http.Client, state, code string) response {
		return d.do(c, http.MethodGet, "/oauth/olist/callback?"+url.Values{"state": {state}, "code": {code}}.Encode(), nil, nil, nil)
	}

	// The callback is owner-only: a browser without the session gets nothing, and
	// that attempt must not burn the state the real owner still needs.
	if r := callback(anon, state, code); r.code != http.StatusUnauthorized {
		t.Fatalf("callback without a session = %d, want 401", r.code)
	}
	// A state nobody issued is refused.
	if r := callback(owner, "not-a-real-state", code); r.code != http.StatusBadRequest {
		t.Fatalf("callback with a forged state = %d, want 400", r.code)
	}
	// A code Olist would reject surfaces as a failed connection, not a success.
	if r := callback(owner, state, "wrong-code"); r.code == http.StatusOK {
		t.Fatalf("callback with a rejected code succeeded: %s", r.body)
	}

	// The state is single use even after a failed attempt, so start again.
	connect = d.do(owner, http.MethodPost, "/admin/connect", url.Values{"account": {"acc-a"}, "csrf_token": {csrf}}, nil, nil)
	location, _ = url.Parse(connect.header.Get("Location"))
	state = location.Query().Get("state")

	ok := callback(owner, state, code)
	if ok.code != http.StatusOK || !strings.Contains(string(ok.body), "Account connected") {
		t.Fatalf("callback = %d %q", ok.code, ok.body)
	}
	if r := callback(owner, state, code); r.code != http.StatusBadRequest {
		t.Fatalf("replayed state = %d, want 400", r.code)
	}

	// Olist was sent the secret from the secret file and the same redirect URI.
	fake.mu.Lock()
	var accepted url.Values
	for _, form := range fake.tokenForms {
		if form.Get("code") == code {
			accepted = form
		}
	}
	fake.mu.Unlock()
	if accepted.Get("client_id") != "cid-a" || accepted.Get("client_secret") != "client-secret" ||
		accepted.Get("redirect_uri") != testOrigin+"/oauth/olist/callback" {
		t.Fatalf("token request = %v", accepted)
	}

	// Connecting wakes the sleeping loop: nobody calls sync here, yet the account
	// is mirrored. Without the wake-up this would wait a day.
	// A full cycle walks every endpoint at the paced rate, so it takes longer than
	// the default wait; the wait is bounded, not open-ended.
	waitForWithin(t, "the sync to run after the account was connected", 3*time.Minute, func() bool {
		for _, resource := range []string{"products", "customers", "orders"} {
			cov, err := d.app.local.Coverage(context.Background(), "acc-a", resource)
			if err != nil || !cov.Complete {
				return false
			}
		}
		return true
	})
	fake.mu.Lock()
	auth := append([]string(nil), fake.apiAuth...)
	fake.mu.Unlock()
	if len(auth) == 0 {
		t.Fatal("the sync never reached the Olist API")
	}
	for _, h := range auth {
		if h != "Bearer access-1" {
			t.Fatalf("API call authenticated with %q", h)
		}
	}
	for _, resource := range []string{"products", "customers", "orders"} {
		cov, err := d.app.local.Coverage(context.Background(), "acc-a", resource)
		if err != nil || !cov.Complete {
			t.Fatalf("coverage for %s = %+v, %v", resource, cov, err)
		}
	}

	// The dashboard now shows the connection and the completed sync.
	dash = d.do(owner, http.MethodGet, "/admin", nil, nil, nil)
	for _, want := range []string{"<p>Connected</p>", ">Reconnect</button>", "complete"} {
		if !strings.Contains(string(dash.body), want) {
			t.Fatalf("dashboard after connecting lacks %q", want)
		}
	}
	// The token never appears on any page the owner can load.
	for _, secret := range []string{"access-1", "refresh-1", "client-secret"} {
		if strings.Contains(string(dash.body), secret) {
			t.Fatalf("dashboard leaked %q", secret)
		}
	}
}

// waitFor polls cond until it holds or a few seconds pass. The sync loop runs on
// its own goroutine, so a test has to wait for its effect, never assume it.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	waitForWithin(t, what, 10*time.Second, cond)
}

// waitForWithin is waitFor with an explicit bound.
func waitForWithin(t *testing.T, what string, bound time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
