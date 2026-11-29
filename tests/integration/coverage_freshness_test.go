//go:build integration

package integration

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestDashboardAndMCPUseInternalCoverage(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.olist.contractOrders = true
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
		{state: "Current", lag: time.Minute, failure: replica.CoverageSyncFailed, fresh: true, failed: true},
		{state: "Behind", lag: limit + time.Microsecond},
		{state: "Not started"},
	} {
		ctx := t.Context()
		if test.state == "Not started" {
			if _, err := e.pool.Exec(ctx, `DELETE FROM replica_coverage WHERE account_id=$1 AND resource=$2`, e.ids[company], replica.Orders.Name); err != nil {
				t.Fatal(err)
			}
		} else {
			observed := time.Now().Add(time.Minute - test.lag)
			if !test.fresh {
				observed = time.Now().Add(-test.lag)
			}
			_, err := e.pool.Exec(ctx, `UPDATE replica_coverage SET last_sync=$3, lag=$4, last_error=NULLIF($5,''), list_observed_at=$6
 WHERE account_id=$1 AND resource=$2`, e.ids[company], replica.Orders.Name, time.Now().Add(time.Hour), test.lag, test.failure, observed)
			if err != nil {
				t.Fatal(err)
			}
		}
		page, row := syncDetail(t, g, session, company, replica.Orders)
		if !strings.Contains(row, ">"+test.state+"<") || strings.Contains(page, "A sync attempt failed: "+replica.Orders.Label) != test.failed {
			t.Fatalf("dashboard: expected %s, failed=%v, got %s", test.state, test.failed, row)
		}
		before := e.olist.callCount()
		res := sendMCP(t, g, e.serviceToken, "tools/call", "search_orders", `{"accounts":["`+company+`"]}`)
		result := parseMCP(t, res)
		if result.IsError || len(result.Data.Accounts) != 1 ||
			!result.Data.Complete || !result.Data.Accounts[0].Complete || strings.Contains(res.body, `"coverage"`) {
			t.Fatalf("MCP: expected a complete page, got %s", res.body)
		}
		if readThrough := e.olist.callCount() > before; readThrough == test.fresh {
			t.Fatalf("MCP: upstream called=%v, fresh=%v", readThrough, test.fresh)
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
