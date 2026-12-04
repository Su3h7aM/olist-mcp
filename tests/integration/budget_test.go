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
		"GATEWAY_BUDGET_DEFAULT_PERCENT": "40", "GATEWAY_BUDGET_BURST": "2",
		"GATEWAY_REQUEST_TIMEOUT": "2s", "GATEWAY_UPSTREAM_TIMEOUT": "1s",
	})
	const company, peer = "empresa_01", "empresa_02"
	e.olist.setLimit(company, "120")
	e.olist.setLimit(peer, "120")
	actor, session := e.operator()
	wholeWeek := func(percent int) accounts.Schedule {
		return accounts.Schedule{{Days: accounts.AllWeekdays, Percent: percent}}
	}
	if _, err := e.store.UpdateBudgetSchedule(t.Context(), company, wholeWeek(1), storage.AuditEvent{ActorID: actor.ID, Action: "account.budget"}); err != nil {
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
	edit := func(mode, percent string) response {
		t.Helper()
		values := url.Values{
			"csrf": {admin.SessionCSRF(session)}, admin.BudgetModeField: {mode}, admin.BudgetShareField: {percent},
			admin.BudgetRowField(0, admin.BudgetStartPart): {"00:00"}, admin.BudgetRowField(0, admin.BudgetEndPart): {"24:00"},
			admin.BudgetRowField(0, admin.BudgetPercentPart): {percent},
		}
		for _, day := range accounts.WeekFromMonday {
			values.Set(admin.BudgetRowField(0, admin.BudgetDayPart(day)), "1")
		}
		return g.send(request{method: http.MethodPost, url: g.callback + path, body: values.Encode(), header: map[string]string{
			"Content-Type": "application/x-www-form-urlencoded", "Cookie": "gateway_session=" + session,
		}})
	}
	if res := edit(admin.BudgetModeFixed, "101"); res.status != http.StatusBadRequest || !strings.Contains(res.body, admin.BudgetPercentRule) || !strings.Contains(res.body, `value="101"`) {
		t.Fatalf("invalid budget did not retain the values and show an error, status %d", res.status)
	}
	if res := edit(admin.BudgetModeFixed, "100"); res.status != http.StatusSeeOther || res.header.Get("Location") != "/accounts/"+company {
		t.Fatalf("save budget status = %d, location = %s", res.status, res.header.Get("Location"))
	}
	e.assertData(g.get(company, "/pedidos"), company, "/pedidos")
	usage := g.send(request{url: g.callback + "/usage", header: map[string]string{"Cookie": "gateway_session=" + session}})
	for _, fragment := range []string{"Olist requests by account", "100% (fixed)", "120 calls/min", "40% (default)", "48 calls/min", "Read-through", `class="tabular-nums">3</dd>`} {
		if usage.status != http.StatusOK || !strings.Contains(usage.body, fragment) {
			t.Errorf("Usage missing %q, status %d", fragment, usage.status)
		}
	}
	// A whole-week schedule row at the default share saves as that fixed share.
	if res := edit(admin.BudgetModeSchedule, "40"); res.status != http.StatusSeeOther {
		t.Fatalf("whole-week schedule at the default share status = %d", res.status)
	}
	usage = g.send(request{url: g.callback + "/usage", header: map[string]string{"Cookie": "gateway_session=" + session}})
	if usage.status != http.StatusOK || strings.Count(usage.body, "48 calls/min") != 2 || strings.Contains(usage.body, "120 calls/min") || !strings.Contains(usage.body, "40% (fixed)") {
		t.Fatalf("a share of 40%% did not give the read rate of the default, status %d", usage.status)
	}
	var audits int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM admin_audit WHERE action='account.budget' AND target=$1 AND actor_id=$2`, e.ids[company], actor.ID).Scan(&audits); err != nil || audits != 3 {
		t.Fatalf("budget audit rows = %d, %v", audits, err)
	}
	e.assertNoSecretsIn("budget Usage view", usage.body, session)
}
