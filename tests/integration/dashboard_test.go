//go:build integration

package integration

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
)

func TestDashboardAccountWorkflow(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	const (
		username   = "operator"
		passphrase = "fake dashboard passphrase"
		company    = "empresa_07"
	)
	if err := admin.NewUsers(e.store).Create(t.Context(), username, []byte(passphrase)); err != nil {
		t.Fatal(err)
	}

	var session *http.Cookie
	var csrf string
	var sessionSecret string
	send := func(method, path string, form url.Values, cookies ...*http.Cookie) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, g.callback+path, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("CF-Connecting-IP", "192.0.2.7")
		if path == "/refresh" {
			req.Header.Set("Datastar-Request", "true")
		}
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	check := func(res *http.Response, status int, fragments ...string) string {
		t.Helper()
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("%s %s: status=%d want=%d read=%v", res.Request.Method, res.Request.URL.Path, res.StatusCode, status, err)
		}
		for _, fragment := range fragments {
			if !bytes.Contains(body, []byte(fragment)) {
				t.Errorf("%s: missing %q", res.Request.URL.Path, fragment)
			}
		}
		extra := []string{passphrase, clientSecret(company)}
		if sessionSecret != "" {
			extra = append(extra, sessionSecret)
		}
		e.assertNoSecretsIn("dashboard response", string(body), extra...)
		return string(body)
	}
	login := func() {
		t.Helper()
		page := send(http.MethodGet, "/login", nil)
		loginCookie := page.Cookies()[0]
		check(page, http.StatusOK, "Sign in")
		form := url.Values{"csrf": {loginCookie.Value}, "username": {username}, "password": {passphrase}}
		res := send(http.MethodPost, "/login", form, loginCookie)
		check(res, http.StatusSeeOther)
		for _, cookie := range res.Cookies() {
			if cookie.Name == "gateway_session" {
				session = cookie
			}
		}
		if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteStrictMode {
			t.Fatal("missing strict session cookie")
		}
		sessionSecret = session.Value
		csrf = admin.SessionCSRF(session.Value)
	}
	post := func(path string, form url.Values) *http.Response {
		t.Helper()
		if form == nil {
			form = make(url.Values)
		}
		form.Set("csrf", csrf)
		return send(http.MethodPost, path, form, session)
	}
	path := "/accounts/" + company
	start := func() (string, *http.Cookie) {
		t.Helper()
		res := post(path+"/authorize", nil)
		check(res, http.StatusSeeOther)
		consent, err := res.Location()
		if err != nil || consent.Scheme+"://"+consent.Host != e.provider.url || consent.Path != "/auth" || consent.Query().Get("code_challenge") == "" {
			t.Fatal("expected an Olist consent URL with PKCE")
		}
		state := consent.Query().Get("state")
		if state == "" {
			t.Fatal("missing OAuth state")
		}
		var oauthCookie *http.Cookie
		for _, cookie := range res.Cookies() {
			if cookie.Name == "gateway_oauth" && cookie.MaxAge > 0 {
				oauthCookie = cookie
			}
		}
		if oauthCookie == nil || !oauthCookie.HttpOnly || oauthCookie.SameSite != http.SameSiteLaxMode || oauthCookie.Path != "/oauth/callback" {
			t.Fatalf("missing or unsafe oauth browser cookie: %+v", oauthCookie)
		}
		e.states = append(e.states, state)
		return state, oauthCookie
	}
	callback := func(form url.Values, cookies ...*http.Cookie) *http.Response {
		t.Helper()
		return send(http.MethodGet, "/oauth/callback?"+form.Encode(), nil, cookies...)
	}

	check(send(http.MethodGet, "/", nil), http.StatusSeeOther)
	login()
	var storedSession []byte
	if err := e.pool.QueryRow(t.Context(), `SELECT session_hash FROM dashboard_sessions`).Scan(&storedSession); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(session.Value))
	if !bytes.Equal(storedSession, hash[:]) {
		t.Fatal("session ID was not stored as a SHA-256 hash")
	}
	// notice opens the account page with the one-time notice that res set.
	notice := func(res *http.Response, fragments ...string) {
		t.Helper()
		for _, cookie := range res.Cookies() {
			if cookie.Name == "gateway_notice" && cookie.MaxAge > 0 {
				check(send(http.MethodGet, path, nil, session, cookie), http.StatusOK, fragments...)
				return
			}
		}
		t.Fatal("missing notice cookie")
	}
	// The home page lists the accounts; with none it opens the add form.
	check(send(http.MethodGet, "/", nil, session), http.StatusOK, `id="accounts-title"`)
	check(send(http.MethodGet, "/add", nil, session), http.StatusOK, `id="add-form"`, "Account ID (slug)")
	check(send(http.MethodGet, "/missing", nil, session), http.StatusNotFound, "Page not found", "Back to accounts")
	check(send(http.MethodGet, "/accounts/missing", nil, session), http.StatusNotFound, "Page not found")
	check(send(http.MethodPost, "/accounts", nil, session), http.StatusForbidden)
	rejected := post("/accounts", url.Values{"slug": {"Bad Slug"}, "name": {"Fictional Warehouse"}, "client_id": {clientID(company)}, "client_secret": {clientSecret(company)}})
	check(rejected, http.StatusBadRequest, "Use 1 to 40 lowercase letters", `aria-invalid="true"`, `value="Fictional Warehouse"`)
	added := post("/accounts", url.Values{"slug": {company}, "name": {"Fictional Warehouse"}, "client_id": {clientID(company)}, "client_secret": {clientSecret(company)}})
	check(added, http.StatusSeeOther)
	if location, _ := added.Location(); location == nil || location.Path != path {
		t.Errorf("add went to %v", location)
	}
	notice(added, ">Fictional Warehouse</span>", "added. Authorize it next.", "Pending authorization", "Authorize")
	renamed := post(path+"/rename", url.Values{"name": {"Fictional Outlet"}})
	check(renamed, http.StatusSeeOther)
	notice(renamed, "Renamed to", ">Fictional Outlet</span>")

	for round := range 2 {
		state, oauthCookie := start()
		values := url.Values{"state": {state}, "code": {e.provider.consent(company)}}
		if round == 0 {
			// Callback without the browser cookie or with a wrong cookie fails and leaves state unconsumed.
			check(callback(values), http.StatusBadRequest, "Invalid or expired authorization state")
			check(callback(values, &http.Cookie{Name: "gateway_oauth", Value: "wrong-browser-nonce"}), http.StatusBadRequest, "Invalid or expired authorization state")
		}
		authorized := callback(values, oauthCookie)
		check(authorized, http.StatusOK, `http-equiv="refresh"`)
		notice(authorized, ">Fictional Outlet</span>", "authorized.", "Active", "expires in")
		check(send(http.MethodGet, path, nil, session), http.StatusOK, "Fictional Outlet", "Reauthorize", "Disable account")
		if round == 0 {
			check(callback(values, oauthCookie), http.StatusBadRequest, "Invalid or expired authorization state", "Back to accounts")
		}
	}
	deniedState, deniedCookie := start()
	denied := callback(url.Values{"state": {deniedState}, "error": {"access_denied"}}, deniedCookie)
	check(denied, http.StatusOK, `http-equiv="refresh"`)
	// A failed attempt sets no toast; the card shows it and the status stays.
	for _, cookie := range denied.Cookies() {
		if cookie.Name == "gateway_notice" && cookie.MaxAge > 0 {
			t.Error("a denied authorization set a notice")
		}
	}
	check(send(http.MethodGet, path, nil, session), http.StatusOK, "Last authorization attempt failed", "Access was refused", "Active")
	// A failed token exchange also answers 200, so that a proxy keeps the way
	// back to the account (D0087).
	failedState, failedCookie := start()
	check(callback(url.Values{"state": {failedState}, "code": {"fake-unknown-code"}}, failedCookie), http.StatusOK, `http-equiv="refresh"`, path)
	check(send(http.MethodGet, path, nil, session), http.StatusOK, "Last authorization attempt failed", "Olist did not accept the client ID or secret", "Active")
	disabled := post(path+"/disable", nil)
	check(disabled, http.StatusSeeOther)
	notice(disabled, ">Fictional Outlet</span>", "disabled.", "Disabled", "Enable")
	enabled := post(path+"/enable", nil)
	check(enabled, http.StatusSeeOther)
	notice(enabled, ">Fictional Outlet</span>", "enabled.", "Active")

	// Listener isolation: web does not serve API routes; API does not serve dashboard routes.
	for _, apiPath := range []string{"/v1/pedidos?contas=" + company, "/healthz", "/readyz", "/metrics"} {
		check(send(http.MethodGet, apiPath, nil, session), http.StatusNotFound)
	}
	for _, webPath := range []string{"/", "/login", "/add", path, "/oauth/callback"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, g.api+webPath, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		check(res, http.StatusNotFound)
	}

	check(post("/logout", nil), http.StatusSeeOther)
	check(send(http.MethodGet, "/", nil, session), http.StatusSeeOther)

	var ciphertext []byte
	if err := e.pool.QueryRow(t.Context(), `SELECT secret_ciphertext FROM client_credentials c JOIN accounts a ON a.id=c.account_id WHERE a.slug=$1`, company).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if len(ciphertext) == 0 || bytes.Contains(ciphertext, []byte(clientSecret(company))) {
		t.Fatal("client secret was not sealed")
	}
	var actions []string
	var missingActors int
	var badIPs int
	if err := e.pool.QueryRow(t.Context(), `SELECT array_agg(action ORDER BY id), count(*) FILTER (WHERE actor_id IS NULL AND action <> 'user.create'),
 count(*) FILTER (WHERE action <> 'user.create' AND client_ip IS DISTINCT FROM '192.0.2.7'::inet) FROM admin_audit`).Scan(&actions, &missingActors, &badIPs); err != nil {
		t.Fatal(err)
	}
	const expected = "user.create,user.login,account.add,account.rename,account.authorize_start,account.authorize,account.authorize_start,account.authorize,account.authorize_start,account.authorize_failed,account.authorize_start,account.authorize_failed,account.disable,account.enable,user.logout"
	if strings.Join(actions, ",") != expected || missingActors != 0 || badIPs != 0 {
		t.Errorf("audit actions %v, missing actors %d, incorrect client IPs %d", actions, missingActors, badIPs)
	}
	g.stop()
	var stages []any
	for _, entry := range e.logs.entries(t, "account authorization failed") {
		if entry["stage"] == "exchange" && (entry["reason"] != "invalid_grant" || entry["http_status"] != 400.0 || entry["account_id"] == nil) {
			t.Errorf("exchange failure log = %v", entry)
		}
		stages = append(stages, entry["stage"])
	}
	if !slices.Equal(stages, []any{"state", "state", "provider_error", "exchange"}) {
		t.Errorf("logged authorization failures = %v", stages)
	}
	e.assertNoSecretsIn("dashboard logs", e.logs.String(), passphrase, clientSecret(company), sessionSecret, "fake-unknown-code")
}
