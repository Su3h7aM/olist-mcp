//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestMCPDatePages(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders
 SET created_at=CASE WHEN account_id=$1 THEN DATE '2026-11-01' WHEN olist_id=42 THEN DATE '2026-11-02' END`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica.orders (account_id,olist_id,order_number,raw,scan_revision,revision)
 SELECT account_id,44,202,'{}',scan_revision,revision FROM replica.orders WHERE account_id=$1 AND olist_id=43`, e.ids[second]); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	const base = `{"entity":"orders","accounts":["empresa_01","empresa_02"],"fields":["order_number"],"limit":1,"order_by":[{"field":"created_at","direction":%q}]`
	for _, tc := range []struct {
		direction string
		want      []int
	}{
		{"asc", []int{100, 101, 200, 201, 202}},
		{"desc", []int{200, 100, 101, 201, 202}},
	} {
		args := fmt.Sprintf(base, tc.direction)
		var got []int
		cursor := ""
		for i := range len(tc.want) {
			request := args + `}`
			if cursor != "" {
				request = fmt.Sprintf(`%s,"cursor":%q}`, args, cursor)
			}
			page := readMCP(t, g, e.serviceToken, request)
			if page.Error != nil || len(page.Rows) != 1 || page.HasMore != (i < len(tc.want)-1) || page.HasMore != (page.Cursor != "") {
				t.Fatalf("%s page %d = %+v", tc.direction, i, page)
			}
			var row struct {
				OrderNumber int `json:"order_number"`
			}
			if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil {
				t.Fatal(err)
			}
			got = append(got, row.OrderNumber)
			cursor = page.Cursor
		}
		if !slices.Equal(got, tc.want) {
			t.Fatalf("%s pages = %v, want %v", tc.direction, got, tc.want)
		}
	}
	args := fmt.Sprintf(base, "asc")
	page := readMCP(t, g, e.serviceToken, args+`,"offset":1}`)
	if page.Error != nil || page.Cursor == "" {
		t.Fatalf("offset page = %+v", page)
	}
	if next := readMCP(t, g, e.serviceToken, fmt.Sprintf(`%s,"cursor":%q}`, args, page.Cursor)); next.Error != nil || len(next.Rows) != 1 {
		t.Fatalf("resume after offset = %+v", next)
	}
	for _, request := range []string{
		fmt.Sprintf(`%s,"offset":0,"cursor":%q}`, args, page.Cursor),
		`{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"id":42,"order_by":[{"field":"created_at","direction":"asc"}]}`,
	} {
		if refused := readMCP(t, g, e.serviceToken, request); refused.Error == nil || refused.Error.Code != "invalid_arguments" {
			t.Fatalf("invalid sort request accepted: %+v", refused)
		}
	}
	if refused := readMCP(t, g, e.serviceToken, fmt.Sprintf(`%s,"cursor":%q}`, fmt.Sprintf(base, "desc"), page.Cursor)); refused.Error == nil || refused.Error.Code != "invalid_cursor" {
		t.Fatalf("cursor accepted with changed sort: %+v", refused)
	}
}

func TestMCPGroupPagesAndTotals(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	account := companies[0]
	seedMCP(t, e, account, 100, "North")
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica.orders
 (account_id,olist_id,created_at,total_value,raw,scan_revision,revision)
 SELECT coverage.account_id, v.id, DATE '2026-01-04' + v.id*7,
  CASE v.id WHEN 1 THEN 10.003 WHEN 2 THEN 10.004 WHEN 3 THEN 10.001 WHEN 4 THEN 10.001 ELSE 1 END,
  '{}',coverage.list_revision,coverage.list_revision
 FROM replica_coverage coverage CROSS JOIN generate_series(1,28) v(id)
 WHERE coverage.account_id=$1 AND coverage.resource='orders'`, e.ids[account]); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(account)
	call := func(args string) typedReadResult { return readMCP(t, g, e.serviceToken, args) }
	const prefix = `{"entity":"orders","accounts":["empresa_01"]`
	const byWeek = prefix + `,"count":true,"group_by":[{"field":"created_at","period":"week"}],"total":true`
	readDates := func(page typedReadResult, size int, more bool) []string {
		t.Helper()
		if page.Error != nil || len(page.Rows) != size || page.Total == nil || *page.Total != 29 || page.HasMore != more || (page.Cursor != "") != more {
			t.Fatalf("group page has %d rows, more=%t, error=%+v, total=%v", len(page.Rows), page.HasMore, page.Error, page.Total)
		}
		var dates []string
		for _, row := range page.Rows {
			var data struct {
				Group struct {
					Date string `json:"created_at"`
				}
			}
			if err := json.Unmarshal(row.Data, &data); err != nil {
				t.Fatal(err)
			}
			dates = append(dates, data.Group.Date)
		}
		return dates
	}
	page := call(byWeek + `,"limit":26}`)
	if got := readDates(page, 26, true); got[0] != "2026-01-05" || got[25] != "2026-06-29" {
		t.Fatalf("first group page = %v", got)
	}
	next := call(fmt.Sprintf(`%s,"limit":26,"cursor":%q}`, byWeek, page.Cursor))
	if got := readDates(next, 3, false); !slices.Equal(got, []string{"2026-07-06", "2026-07-13", ""}) {
		t.Fatalf("second group page = %v", got)
	}
	readDates(call(byWeek+`}`), 10, true)
	readDates(call(byWeek+`,"limit":75}`), 29, false)
	readDates(call(byWeek+`,"offset":100}`), 0, false)
	if large := call(byWeek + `,"limit":76}`); large.Error == nil || large.Error.Code != "query_limit" {
		t.Fatalf("group limit = %+v", large)
	}
	countRank := call(byWeek + `,"order_by":[{"metric":"count","direction":"desc"}],"limit":2}`)
	if got := readDates(countRank, 2, true); !slices.Equal(got, []string{"", "2026-01-05"}) {
		t.Fatalf("count rank = %v", got)
	}
	if next := call(fmt.Sprintf(`%s,"order_by":[{"metric":"count","direction":"desc"}],"limit":2,"cursor":%q}`, byWeek, countRank.Cursor)); readDates(next, 2, true)[0] != "2026-01-12" {
		t.Fatalf("next count rank = %+v", next)
	}
	const ranked = byWeek + `,"sum":["amount"],"order_by":[{"metric":"sum","field":"amount","direction":"desc"}],"limit":2`
	// Equal displayed amounts can have distinct ranks. Exact ties use the group key.
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders SET total_value=NULL WHERE account_id=$1 AND created_at IS NULL`, e.ids[account]); err != nil {
		t.Fatal(err)
	}
	page = call(ranked + `}`)
	if got := readDates(page, 2, true); !slices.Equal(got, []string{"2026-01-12", "2026-01-05"}) {
		t.Fatalf("sum rank = %v", got)
	}
	resume := fmt.Sprintf(`%s,"cursor":%q}`, ranked, page.Cursor)
	if got := readDates(call(resume), 2, true); !slices.Equal(got, []string{"2026-01-19", "2026-01-26"}) {
		t.Fatalf("next sum rank = %v", got)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders SET total_value=100 WHERE account_id=$1 AND olist_id=1`, e.ids[account]); err != nil {
		t.Fatal(err)
	}
	if changed := call(resume); changed.Error == nil || changed.Error.Code != "invalid_cursor" {
		t.Fatalf("changed metric boundary = %+v", changed)
	}

	const noMatches = prefix + `,"where":[{"field":"id","operator":"eq","values":[9999]}],"total":true`
	for _, suffix := range []string{`,"fields":["id"]}`, `,"count":true,"group_by":["status"]}`} {
		page := call(noMatches + suffix)
		if page.Error != nil || len(page.Rows) != 0 || page.Total == nil || *page.Total != 0 || page.HasMore {
			t.Fatalf("empty result = %+v", page)
		}
	}
	ungrouped := call(noMatches + `,"count":true}`)
	if ungrouped.Error != nil || len(ungrouped.Rows) != 1 || ungrouped.Total == nil || *ungrouped.Total != 1 || !strings.Contains(string(ungrouped.Rows[0].Data), `"count":0`) {
		t.Fatalf("empty ungrouped result = %+v", ungrouped)
	}
	const listed = prefix + `,"fields":["id"],"total":true,"limit":1`
	page = call(listed + `}`)
	if page.Error != nil || page.Total == nil || *page.Total != 30 || page.Cursor == "" {
		t.Fatalf("row total = %+v", page)
	}
	for _, suffix := range []string{fmt.Sprintf(`,"cursor":%q}`, page.Cursor), `,"offset":100}`} {
		next := call(listed + suffix)
		if next.Error != nil || next.Total == nil || *next.Total != 30 {
			t.Fatalf("row total after paging = %+v", next)
		}
	}
	if page := call(prefix + `,"fields":["id"]}`); page.Error != nil || page.Total != nil {
		t.Fatalf("unrequested total = %+v", page)
	}
}

func TestMCPGroupInstantAndLongKey(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.contacts SET created_at=TIMESTAMPTZ '2026-06-01 02:00:00+00', name=repeat('z',3000)`); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	const base = `{"entity":"contacts","accounts":["empresa_01","empresa_02"],"count":true,"limit":1`
	for _, tc := range []struct{ period, want string }{{"day", "2026-05-31"}, {"week", "2026-05-25"}, {"month", "2026-05-01"}} {
		args := fmt.Sprintf(`%s,"group_by":[{"field":"created_at","period":%q},"name"]`, base, tc.period)
		page := readMCP(t, g, e.serviceToken, args+`}`)
		if page.Error != nil || len(page.Rows) != 1 || !strings.Contains(string(page.Rows[0].Data), `"created_at":"`+tc.want+`"`) || !page.HasMore || len(page.Cursor) == 0 || len(page.Cursor) > 2048 {
			t.Fatalf("%s page has %d rows, cursor length %d, error %+v", tc.period, len(page.Rows), len(page.Cursor), page.Error)
		}
		next := readMCP(t, g, e.serviceToken, fmt.Sprintf(`%s,"cursor":%q}`, args, page.Cursor))
		if next.Error != nil || len(next.Rows) != 1 || next.HasMore || next.Rows[0].Account == page.Rows[0].Account {
			t.Fatalf("%s next page has %d rows, more=%t, error %+v", tc.period, len(next.Rows), next.HasMore, next.Error)
		}
	}
}
