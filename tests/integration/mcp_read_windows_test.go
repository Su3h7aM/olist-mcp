//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestMCPReadWindowAdmission(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	first, second := companies[0], companies[1]
	g := e.start()
	g.authorize(first, second)
	ctx := t.Context()
	resource := replica.SyncedResource("invoices")
	month := replica.MonthWindow("issue_date", time.Now())
	day := month.Start.Format(time.DateOnly)
	nextDay := month.Start.AddDate(0, 0, 1).Format(time.DateOnly)
	call := func(args string) typedReadResult { return readMCP(t, g, e.serviceToken, args) }
	request := func(accounts, fields, predicates string) string {
		return `{"entity":"invoices","accounts":[` + accounts + `],` + fields + `,"where":[` + predicates + `]}`
	}
	dateFilter := func(field, op, day string) string {
		return fmt.Sprintf(`{"field":%q,"operator":%q,"values":[%q]}`, field, op, day)
	}
	fields := `"fields":["id"],"limit":1,"total":true`
	firstAccount := fmt.Sprintf("%q", first)
	bothAccounts := fmt.Sprintf("%q,%q", first, second)
	predicate := dateFilter("issue_date", "eq", day)
	firstQuery := request(firstAccount, fields, predicate)
	checkNotReady := func(args string, dateGap bool) {
		t.Helper()
		result := call(args)
		if result.Error == nil || result.Error.Code != "data_not_ready" || result.Error.RetryAfter < 1 ||
			strings.Contains(result.Error.Message, "narrower date range") != dateGap {
			t.Fatalf("read gap = %+v, error %v", result, result.Error)
		}
	}
	checkDemand := func(account string, w replica.Window) {
		t.Helper()
		var requested bool
		err := e.pool.QueryRow(ctx, `SELECT requested_at IS NOT NULL FROM replica_window_coverage WHERE `+replica.WindowKeySQL,
			w.Key(e.ids[account], resource)...).Scan(&requested)
		if err != nil || !requested {
			t.Fatalf("window demand for %s = %t, %v", account, requested, err)
		}
	}
	waitProof := func(account string) {
		t.Helper()
		waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for waitCtx.Err() == nil {
			var ready bool
			err := e.pool.QueryRow(waitCtx, `SELECT generation IS NOT NULL FROM replica_window_coverage WHERE `+replica.WindowKeySQL,
				month.Key(e.ids[account], resource)...).Scan(&ready)
			if err == nil && ready {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("did not publish window for %s", account)
	}
	checkNotReady(firstQuery, true)
	checkDemand(first, month)
	stop := startWindowRunner(t, e.pool, resource, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		params, err := url.ParseQuery(req.RawQuery)
		if err != nil || req.Path != "/notas" || params.Get("dataInicial") != day {
			return nil, fmt.Errorf("unexpected invoice window request")
		}
		ids := []int{7, 8, 9}
		if account == e.ids[second] {
			ids = []int{7}
		}
		rows := make([]json.RawMessage, 0, len(ids))
		for _, id := range ids {
			date := day
			if id == 9 {
				date = nextDay
			}
			rows = append(rows, fmt.Appendf(nil, `{"id":%d,"tipo":"S","situacao":6,"dataEmissao":%q}`, id, date))
		}
		return replyWindow(t, 0, len(rows), rows)
	}, nil)
	waitProof(first)

	page := call(firstQuery)
	if page.Error != nil || len(page.Rows) != 1 || page.Cursor == "" || page.Total == nil || *page.Total != 2 {
		t.Fatalf("window page during initial load = %+v, error %v", page, page.Error)
	}
	continued := strings.TrimSuffix(firstQuery, "}") + fmt.Sprintf(`,"cursor":%q}`, page.Cursor)
	if next := call(continued); next.Error != nil || len(next.Rows) != 1 || next.HasMore || !strings.Contains(string(next.Rows[0].Data), `"id":8`) {
		t.Fatalf("window cursor continuation = %+v, error %v", next, next.Error)
	}
	bothQuery := request(bothAccounts, fields, predicate)
	checkNotReady(bothQuery, true)
	waitProof(second)
	stop()
	if both := call(bothQuery); both.Error != nil || both.Total == nil || *both.Total != 3 {
		t.Fatalf("both accounts = %+v, error %v", both, both.Error)
	}
	checkNotReady(request(firstAccount, fields, ""), false)
	checkNotReady(request(firstAccount, fields, dateFilter("expected_date", "eq", day)), false)
	checkNotReady(request(firstAccount, fields, dateFilter("issue_date", "gte", day)), false)
	unloaded := month
	unloaded.Start, unloaded.End = month.Start.AddDate(0, -1, 0), month.Start
	checkNotReady(request(firstAccount, fields, dateFilter("issue_date", "eq", unloaded.Start.Format(time.DateOnly))), true)
	checkDemand(first, unloaded)
	details := request(firstAccount, `"sum":["discount_amount"]`, predicate)
	checkNotReady(details, false)
	if _, err := e.pool.Exec(ctx, `UPDATE replica.invoices SET detail='{}',detail_pending=false,discount_amount=1
		WHERE account_id=$1 AND olist_id IN (7,8)`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	if result := call(details); result.Error != nil || len(result.Rows) != 1 || !strings.Contains(string(result.Rows[0].Data), `"2.00"`) {
		t.Fatalf("detail metric inside window = %+v, error %v", result, result.Error)
	}

	if _, err := e.pool.Exec(ctx, `UPDATE replica_window_coverage SET generation=nextval('replica.observation_revision') WHERE `+replica.WindowKeySQL,
		month.Key(e.ids[first], resource)...); err != nil {
		t.Fatal(err)
	}
	if result := call(continued); result.Error == nil || result.Error.Code != "invalid_cursor" || !strings.Contains(result.Error.Message, "without a cursor") {
		t.Fatalf("cursor after new window generation = %+v", result)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE replica_window_coverage SET observed_at=statement_timestamp()-interval '8 hours' WHERE `+replica.WindowKeySQL,
		month.Key(e.ids[first], resource)...); err != nil {
		t.Fatal(err)
	}
	checkNotReady(firstQuery, true)
	checkDemand(first, month)

	// A split month proves only the requested days. Day two can prove an
	// empty result even though it has no member rows and later days are absent.
	key := month.Key(e.ids[first], resource)
	if _, err := e.pool.Exec(ctx, `UPDATE replica_window_coverage SET split=true,generation=NULL WHERE `+replica.WindowKeySQL, key...); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO replica_window_coverage
		(account_id,resource,date_field,window_start,window_end,list_key,generation,observed_at)
		SELECT c.account_id,c.resource,c.date_field,c.window_start+n,c.window_start+n+1,c.list_key,
		CASE WHEN n=1 THEN nextval('replica.observation_revision') END,statement_timestamp()
		FROM replica_window_coverage c CROSS JOIN generate_series(0,1) n WHERE `+replica.WindowKeySQL, key...); err != nil {
		t.Fatal(err)
	}
	if empty := call(request(firstAccount, fields, dateFilter("issue_date", "eq", nextDay))); empty.Error != nil || empty.Total == nil || *empty.Total != 0 {
		t.Fatalf("fresh empty day in a split month = %+v, error %v", empty, empty.Error)
	}
	end := dateFilter("issue_date", "lte", nextDay)
	checkNotReady(request(firstAccount, fields, dateFilter("issue_date", "gte", day)+","+end), true)
	checkDemand(first, replica.Window{DateField: month.DateField, Start: month.Start, End: month.Start.AddDate(0, 0, 1)})

	if _, err := e.pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_revision,list_observed_at)
		VALUES ($1,'invoices',1,statement_timestamp()) ON CONFLICT (account_id,resource) DO UPDATE
		SET list_revision=excluded.list_revision,list_observed_at=excluded.list_observed_at`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	if page := call(bothQuery); page.Error != nil || page.Total == nil || *page.Total != 3 {
		t.Fatalf("whole-list and window proofs together = %+v, error %v", page, page.Error)
	}
}
