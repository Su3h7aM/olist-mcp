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
		page, row := syncDetail(t, g, session, company, replica.Orders)
		if !strings.Contains(row, ">"+test.state+"<") || strings.Contains(page, "A sync attempt failed: "+replica.Orders.Label) != test.failed {
			t.Fatalf("dashboard: expected %s, failed=%v, got %s", test.state, test.failed, row)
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

// syncDetail is the sync detail of an account, as the dashboard shows it at the
// address of that detail: the page and the part about one resource.
func syncDetail(t *testing.T, g *instance, session, account string, resource replica.Resource) (page, row string) {
	t.Helper()
	res := g.send(request{url: g.callback + "/sync/" + account, header: map[string]string{"Cookie": "gateway_session=" + session}})
	_, row, found := strings.Cut(res.body, `<li id="sync-resource-`+resource.Name+`"`)
	if res.status != http.StatusOK || !found {
		t.Fatalf("sync detail of %s: HTTP %d, resource found %v", account, res.status, found)
	}
	row, _, _ = strings.Cut(row, "</li>")
	return res.body, row
}
