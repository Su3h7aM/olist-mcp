//go:build integration

package integration

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestDashboardAndMCPCoverageFreshness(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	company := companies[0]
	seedMCP(t, e, company, 100, "North")
	g := e.start()
	g.authorize(company)
	_, session := e.operator()
	limit := 2 * replica.Orders.Interval
	for _, test := range []struct {
		state, failure string
		lag            time.Duration
		fresh, failed  bool
	}{
		{state: "Current", lag: limit, fresh: true},
		{state: "Behind", lag: limit + time.Microsecond},
		{state: "Current", lag: time.Minute, failure: replica.CoverageSyncFailed, fresh: true, failed: true},
		{state: "Not started"},
	} {
		ctx := t.Context()
		if test.state == "Not started" {
			if _, err := e.pool.Exec(ctx, `DELETE FROM replica_coverage WHERE account_id=$1 AND resource=$2`, e.ids[company], replica.Orders.Name); err != nil {
				t.Fatal(err)
			}
		} else {
			_, err := e.pool.Exec(ctx, `UPDATE replica_coverage SET last_sync=$3, lag=$4, last_error=NULLIF($5,'')
 WHERE account_id=$1 AND resource=$2`, e.ids[company], replica.Orders.Name, time.Now().Add(time.Hour), test.lag, test.failure)
			if err != nil {
				t.Fatal(err)
			}
		}
		dashboard := g.send(request{url: g.callback + "/sync", header: map[string]string{"Cookie": "gateway_session=" + session}})
		_, section, found := strings.Cut(dashboard.body, `<section aria-labelledby="sync-account-`+company+`"`)
		section, _, _ = strings.Cut(section, "</section>")
		if dashboard.status != http.StatusOK || !found || !strings.Contains(section, ">"+test.state+"<") ||
			strings.Contains(section, "A sync attempt failed") != test.failed {
			t.Fatalf("dashboard: expected %s, failed=%v, got HTTP %d: %s", test.state, test.failed, dashboard.status, section)
		}
		res := sendMCP(t, g, e.serviceToken, "tools/call", "search_orders", `{"accounts":["`+company+`"]}`)
		result := parseMCP(t, res)
		complete := test.fresh && !test.failed
		if result.IsError || len(result.Data.Accounts) != 1 ||
			result.Data.Complete != complete || result.Data.Accounts[0].Complete != complete {
			t.Fatalf("MCP: expected complete=%v, got %+v", complete, result)
		}
		coverage := result.Data.Accounts[0].Coverage
		if coverage.Fresh != test.fresh || coverage.SyncFailed != test.failed {
			t.Fatalf("MCP: expected fresh=%v, failed=%v, got %+v", test.fresh, test.failed, coverage)
		}
	}
}
