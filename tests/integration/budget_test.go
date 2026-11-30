//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestDashboardBudgetChangeAppliesToRunningGateway(t *testing.T) {
	e := newEnv(t, map[string]string{
		"GATEWAY_BUDGET_DEFAULT_READ_PERCENT": "40", "GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT": "35", "GATEWAY_BUDGET_BURST": "2",
		"GATEWAY_REQUEST_TIMEOUT": "2s", "GATEWAY_UPSTREAM_TIMEOUT": "1s",
	})
	const company, peer = "empresa_01", "empresa_02"
	e.olist.setLimit(company, "120")
	e.olist.setLimit(peer, "120")
	actor, session := e.operator()
	share := accounts.BudgetShare{ReadPercent: 1, WritePercent: 50}
	if _, err := e.store.UpdateBudgetShare(t.Context(), company, share, storage.AuditEvent{ActorID: actor.ID, Action: "account.budget"}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(company, peer)
	for range 2 {
		e.assertData(g.get(company, "/pedidos"), company, "/pedidos")
	}
	if res := g.get(company, "/pedidos"); res.status != http.StatusTooManyRequests || len(e.olist.callsOf(company)) != 2 {
		t.Fatalf("stored budget allowed an extra upstream call, status %d", res.status)
	}
	e.assertData(g.get(peer, "/pedidos"), peer, "/pedidos")

	path := "/accounts/" + company + "/budget"
	edit := func(read, write string) response {
		t.Helper()
		values := url.Values{"csrf": {admin.SessionCSRF(session)}, "read_percent": {read}, "write_percent": {write}}
		return g.send(request{method: http.MethodPost, url: g.callback + path, body: values.Encode(), header: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded", "Cookie": "gateway_session=" + session,
		}})
	}
	if res := edit("101", "75"); res.status != http.StatusBadRequest || !strings.Contains(res.body, admin.BudgetPercentRule) || !strings.Contains(res.body, `value="75"`) {
		t.Fatalf("invalid budget did not retain the values and show an error, status %d", res.status)
	}
	if res := edit("100", "75"); res.status != http.StatusSeeOther || res.header.Get("Location") != "/accounts/"+company {
		t.Fatalf("save budget status = %d, location = %s", res.status, res.header.Get("Location"))
	}
	e.assertData(g.get(company, "/pedidos"), company, "/pedidos")
	usage := g.send(request{url: g.callback + "/usage", header: map[string]string{"Cookie": "gateway_session=" + session}})
	for _, fragment := range []string{"Olist requests by account", "100%", "75%", "120 calls/min", "Default (40%)", "48 calls/min", "Default (35%)", "Read-through", `class="tabular-nums">3</dd>`} {
		if usage.status != http.StatusOK || !strings.Contains(usage.body, fragment) {
			t.Errorf("Usage missing %q, status %d", fragment, usage.status)
		}
	}
	if res := edit("", "75"); res.status != http.StatusSeeOther {
		t.Fatalf("clear read override status = %d", res.status)
	}
	usage = g.send(request{url: g.callback + "/usage", header: map[string]string{"Cookie": "gateway_session=" + session}})
	if usage.status != http.StatusOK || strings.Count(usage.body, "48 calls/min") != 2 || strings.Contains(usage.body, "120 calls/min") {
		t.Fatalf("reset did not restore the configured read rate, status %d", usage.status)
	}
	var audits int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM admin_audit WHERE action='account.budget' AND target=$1 AND actor_id=$2`, e.ids[company], actor.ID).Scan(&audits); err != nil || audits != 3 {
		t.Fatalf("budget audit rows = %d, %v", audits, err)
	}
	e.assertNoSecretsIn("budget Usage view", usage.body, session)
}
