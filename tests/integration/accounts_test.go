//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"testing"
)

// Routes with the same external IDs in all accounts.
var sharedRoutes = []string{"/pedidos", "/pedidos/1", "/contatos/1", "/produtos/1", "/estoque/1"}

func TestSixAccountsDoNotMixData(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize(companies...)

	var wg sync.WaitGroup
	const rounds = 5
	for range rounds {
		for _, company := range companies {
			for _, route := range sharedRoutes {
				wg.Go(func() {
					r := g.read(company, route)
					if route == "/pedidos" {
						r.url += "?nomeCliente=" + privateQuery
					}
					res := try(r)
					if res.err != nil {
						t.Error(res.err)
						return
					}
					e.assertData(res, company, route)
				})
			}
		}
	}
	wg.Wait()

	for _, company := range companies {
		// The fake Olist names the company after the token that it got.
		calls := e.olist.callsOf(company)
		if len(calls) != rounds*len(sharedRoutes) {
			t.Errorf("%s: upstream calls = %d", company, len(calls))
		}
		for _, c := range calls {
			wantQuery := ""
			if c.path == "/pedidos" {
				wantQuery = "nomeCliente=" + privateQuery
			}
			if c.query != wantQuery {
				t.Errorf("%s %s: upstream query = %q, want %q", company, c.path, c.query, wantQuery)
			}
		}
	}
	g.assertMetrics(
		`gateway_requests_total{route="/pedidos/{idPedido}",account="empresa_06",credential="partner",status="200",code=""} 5`,
		`gateway_upstream_attempts_total{account="empresa_01"} 25`,
		`gateway_account_state{account="empresa_03",state="active"} 1`,
		`gateway_account_scrape_success 1`,
	)
}

func TestOnlyAuthorizedAccountsRead(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	ready := func() {
		t.Helper()
		if res := g.send(request{url: g.api + "/readyz"}); res.status != http.StatusOK {
			t.Errorf("readiness = %d %s", res.status, res.body)
		}
	}
	// Readiness does not need an authorized account.
	ready()
	e.assertError(g.get("empresa_01", "/pedidos"), http.StatusConflict, "account_not_authorized")
	g.authorize("empresa_01")
	e.assertData(g.get("empresa_01", "/pedidos"), "empresa_01", "/pedidos")
	e.assertError(g.get("empresa_02", "/pedidos"), http.StatusConflict, "account_not_authorized")
	e.assertError(g.get("empresa_99", "/pedidos"), http.StatusNotFound, "account_not_found")
	ready()

	// The user denies the consent of an account.
	deniedState, deniedCookie := g.consentURL("empresa_02")
	denied := url.Values{"state": {deniedState}, "error": {"access_denied"}}
	if res := g.send(request{url: g.callback + "/oauth/callback?" + denied.Encode(), header: map[string]string{"Cookie": deniedCookie}}); res.status != http.StatusBadRequest {
		t.Errorf("denied consent = %d", res.status)
	}
	e.assertError(g.get("empresa_02", "/pedidos"), http.StatusConflict, "account_not_authorized")

	// A login to another company is refused.
	g.authorize("empresa_03")
	wrongState, wrongCookie := g.consentURL("empresa_03")
	wrong := url.Values{"state": {wrongState}, "code": {e.provider.consent("empresa_04")}}
	if res := g.send(request{url: g.callback + "/oauth/callback?" + wrong.Encode(), header: map[string]string{"Cookie": wrongCookie}}); res.status == http.StatusOK {
		t.Errorf("consent of another company = %d %s", res.status, res.body)
	}

	if err := e.store.Disable(t.Context(), "empresa_01"); err != nil {
		t.Fatal(err)
	}
	e.assertError(g.get("empresa_01", "/pedidos"), http.StatusConflict, "account_not_authorized")
	if got := len(e.olist.callsOf("empresa_02")); got != 0 {
		t.Errorf("upstream calls of an account with no authorization = %d", got)
	}
	g.assertMetrics(
		`gateway_account_state{account="empresa_01",state="disabled"} 1`,
		`gateway_account_state{account="empresa_02",state="pending_authorization"} 1`,
	)
}

func TestRestartKeepsTheTokens(t *testing.T) {
	e := newEnv(t, nil)
	first := e.start()
	first.authorize(companies...)
	e.assertData(first.get("empresa_04", "/pedidos/1"), "empresa_04", "/pedidos/1")
	first.stop()
	if res := try(first.read("empresa_04", "/pedidos/1")); res.err == nil {
		t.Fatalf("the stopped gateway answers: %d", res.status)
	}

	issued := len(e.provider.knownSecrets())
	second := e.start()
	for _, company := range companies {
		e.assertData(second.get(company, "/pedidos/1"), company, "/pedidos/1")
	}
	if got := len(e.provider.knownSecrets()); got != issued {
		t.Errorf("the restart needed new credentials: %d, want %d", got, issued)
	}
}

// The database holds no token and no client secret in the clear.
func TestStoredCredentialsAreSealed(t *testing.T) {
	e := newEnv(t, nil)
	e.start().authorize(companies...)
	for _, table := range []string{"accounts", "client_credentials", "oauth_tokens", "oauth_authorization_states"} {
		rows, err := e.pool.Query(t.Context(), "SELECT row_to_json(t)::text || ' ' || t::text FROM "+table+" t")
		if err != nil {
			t.Fatal(err)
		}
		var dump string
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				t.Fatal(err)
			}
			dump += fmt.Sprintln(row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		for _, secret := range e.provider.knownSecrets() {
			// A bytea shows as hex.
			if contains(dump, secret) {
				t.Errorf("%s holds a secret in the clear", table)
			}
		}
		for _, company := range companies {
			if contains(dump, clientSecret(company)) || contains(dump, identity(company)) {
				t.Errorf("%s holds data of %s in the clear", table, company)
			}
		}
	}
}
