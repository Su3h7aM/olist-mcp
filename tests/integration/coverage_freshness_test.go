//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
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

func TestDashboardShowsProgressWithStaleCoverage(t *testing.T) {
	e := newEnv(t, nil)
	mixed, complete := companies[0], companies[1]
	ctx := t.Context()
	now := time.Now()
	for _, company := range []string{mixed, complete} {
		for _, resource := range replica.SyncedResources() {
			var observed *time.Time
			switch {
			case company == mixed && resource == replica.Contacts:
			case company == mixed && resource == replica.Payables:
				stale := now.Add(-3 * resource.Interval)
				observed = &stale
			default:
				observed = &now
			}
			if _, err := e.pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,initial_load_done,last_sync,list_observed_at)
 VALUES ($1,$2,$3,$4,$4)`, e.ids[company], resource.Name, observed != nil, observed); err != nil {
				t.Fatal(err)
			}
			if observed != nil {
				if _, err := e.pool.Exec(ctx, `INSERT INTO `+resource.ScanTable()+` (account_id,revision,ready) VALUES ($1,1,true)`, e.ids[company]); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	checkpoint, err := json.Marshal(replicasync.Checkpoint{Stage: replicasync.StageList, Sweep: 1, Offset: 100, Total: 400, Started: now})
	if err != nil {
		t.Fatal(err)
	}
	kind := replicasync.JobKind(replica.Contacts)
	job, err := jobs.NewQueue(e.pool).Enqueue(ctx, jobs.Request{Kind: kind, AccountID: e.ids[mixed], IdempotencyKey: kind, NextRun: now.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE jobs SET checkpoint=$2 WHERE id=$1`, job, checkpoint); err != nil {
		t.Fatal(err)
	}

	g := e.start()
	g.authorize(mixed, complete)
	_, session := e.operator()
	page, resource := syncDetail(t, g, session, mixed, replica.Contacts)
	total := len(replica.SyncedResources())
	mixedProgress := fmt.Sprintf("%d of %d resources up to date", total-2, total)
	completeProgress := fmt.Sprintf("%d of %d resources up to date", total, total)
	for slug, fragments := range map[string][]string{
		mixed:    {"Needs attention", mixedProgress, "Behind: Payables", `value="100" aria-label="Contacts initial load"`},
		complete: {">Current<", completeProgress, fmt.Sprintf(`value="%d" aria-label="Resources up to date"`, total)},
	} {
		_, row, found := strings.Cut(page, `<li id="sync-row-`+slug+`"`)
		if !found {
			t.Fatalf("missing account %s", slug)
		}
		row, _, _ = strings.Cut(row, "</li>")
		for _, fragment := range fragments {
			if !strings.Contains(row, fragment) {
				t.Errorf("%s row missing %q", slug, fragment)
			}
		}
	}
	if !strings.Contains(page, "1 up to date · 1 loading · 5 need attention") {
		t.Error("sync summary does not count loading accounts with alerts")
	}
	if !strings.Contains(resource, "List: 100 of 400 (25%)") {
		t.Error("Contacts detail does not show progress")
	}
	_, detail, _ := strings.Cut(page, `id="detail-dialog"`)
	if !strings.Contains(detail, mixedProgress) {
		t.Error("sync detail does not show account progress")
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
