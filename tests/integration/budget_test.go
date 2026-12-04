//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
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
	// Simulate a row written before migration 061.
	if _, err := e.pool.Exec(t.Context(), `UPDATE accounts SET budget_schedule='[{"days":[0,1,2,3,4,5,6],"start":"00:00","end":"00:00","percent":1}]' WHERE id=$1`, e.ids[company]); err != nil {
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
			"csrf": {admin.SessionCSRF(session)}, admin.BudgetModeField: {mode}, admin.BudgetShareField: {percent}, admin.BudgetBaseField: {percent},
		}
		if mode == admin.BudgetModeSchedule {
			// Cover one minute of the week at the same share. Fake-clock tests
			// exercise changes in rate at the boundaries.
			values.Set(admin.BudgetRowField(0, admin.BudgetStartPart), "00:00")
			values.Set(admin.BudgetRowField(0, admin.BudgetEndPart), "00:01")
			values.Set(admin.BudgetRowField(0, admin.BudgetPercentPart), percent)
			values.Set(admin.BudgetRowField(0, admin.BudgetDayPart(accounts.WeekFromMonday[0])), "1")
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
	if res := edit(admin.BudgetModeSchedule, "35"); res.status != http.StatusSeeOther {
		t.Fatalf("schedule save status = %d", res.status)
	}
	var validObject bool
	if err := e.pool.QueryRow(t.Context(), `SELECT jsonb_typeof(budget_schedule) = 'object' AND budget_schedule->>'base_share' = '35' AND jsonb_array_length(budget_schedule->'ranges') = 1 FROM accounts WHERE id=$1`, e.ids[company]).Scan(&validObject); err != nil || !validObject {
		t.Fatalf("stored schedule object = %t, %v", validObject, err)
	}
	usage = g.send(request{url: g.callback + "/usage", header: map[string]string{"Cookie": "gateway_session=" + session}})
	if usage.status != http.StatusOK || !strings.Contains(usage.body, "42 calls/min") || !strings.Contains(usage.body, "35% (schedule)") {
		t.Fatalf("schedule did not give the rate of the base share, status %d", usage.status)
	}
	if res := edit(admin.BudgetModeDefault, ""); res.status != http.StatusSeeOther {
		t.Fatalf("reset status = %d", res.status)
	}
	var usesDefault bool
	if err := e.pool.QueryRow(t.Context(), `SELECT budget_schedule IS NULL FROM accounts WHERE id=$1`, e.ids[company]).Scan(&usesDefault); err != nil || !usesDefault {
		t.Fatalf("reset stored SQL NULL = %t, %v", usesDefault, err)
	}
	usage = g.send(request{url: g.callback + "/usage", header: map[string]string{"Cookie": "gateway_session=" + session}})
	if usage.status != http.StatusOK || strings.Count(usage.body, "48 calls/min") != 2 || strings.Contains(usage.body, "35% (schedule)") {
		t.Fatalf("reset did not restore the default, status %d", usage.status)
	}
	var audits int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM admin_audit WHERE action='account.budget' AND target=$1 AND actor_id=$2`, e.ids[company], actor.ID).Scan(&audits); err != nil || audits != 3 {
		t.Fatalf("budget audit rows = %d, %v", audits, err)
	}
	e.assertNoSecretsIn("budget Usage view", usage.body, session)
}
