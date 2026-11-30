//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type typedReadResult struct {
	query.ReadPage
	Error *query.ReadError `json:"error"`
}

func readMCP(t *testing.T, g *instance, token, args string) typedReadResult {
	t.Helper()
	res := sendMCP(t, g, token, "tools/call", "read", args)
	var envelope struct {
		Result struct {
			Data typedReadResult `json:"structuredContent"`
		}
	}
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &envelope) != nil || envelope.Result.Data.Rows == nil && envelope.Result.Data.Error == nil {
		t.Fatalf("read tool returned HTTP %d %s", res.status, res.body)
	}
	return envelope.Result.Data
}

func TestTypedMCPRead(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	actor := admin.Actor{}
	partner, err := e.creds.Create(t.Context(), actor, "Typed read partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, partner.Token)
	grant := filteredGrant("", replica.ListOrders, map[string][]string{"situacao": {"3"}})
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first}, []storage.ModuleGrant{grant}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	before := e.olist.callCount()
	call := func(args string) typedReadResult { return readMCP(t, g, e.serviceToken, args) }
	for _, entity := range []string{"orders", "contacts", "products"} {
		result := call(fmt.Sprintf(`{"entity":%q,"accounts":["empresa_01","empresa_02"],"fields":["id"]}`, entity))
		if result.Error != nil || len(result.Rows) < 2 || result.Rows[0].Account == result.Rows[len(result.Rows)-1].Account {
			t.Fatalf("multi-account %s result = %+v", entity, result)
		}
	}
	const base = `{"entity":"orders","accounts":["empresa_01"],"fields":["id","order_number"],"include":[{"relation":"items","fields":["quantity"],"limit":2,"include":[{"relation":"product","fields":["sku"]}]}],"limit":1`
	page := call(base + `}`)
	if page.Error != nil || len(page.Rows) != 1 || page.Cursor == "" || !page.HasMore || !strings.Contains(string(page.Rows[0].Data), "North sku") {
		t.Fatalf("first page = %+v", page)
	}
	next := call(fmt.Sprintf(`%s,"cursor":%q}`, base, page.Cursor))
	if next.Error != nil || len(next.Rows) != 1 || next.Cursor != "" || next.HasMore || !strings.Contains(string(next.Rows[0].Data), `"id":43`) {
		t.Fatalf("next page = %+v", next)
	}
	for _, args := range []string{
		fmt.Sprintf(`%s,"cursor":%q}`, strings.Replace(base, `"limit":1`, `"limit":2`, 1), page.Cursor),
		fmt.Sprintf(`%s,"cursor":%q}`, strings.Replace(base, first, second, 1), page.Cursor),
	} {
		if result := call(args); result.Error == nil || result.Error.Code != "invalid_cursor" {
			t.Fatalf("cursor scope = %+v", result)
		}
	}
	if result := readMCP(t, g, partner.Token, fmt.Sprintf(`%s,"cursor":%q}`, base, page.Cursor)); result.Error == nil || result.Error.Code != "invalid_cursor" {
		t.Fatalf("cursor credential = %+v", result)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica_coverage SET list_observed_at=statement_timestamp() WHERE account_id=$1 AND resource=$2`, e.ids[first], replica.Orders.Name); err != nil {
		t.Fatal(err)
	}
	if result := call(fmt.Sprintf(`%s,"cursor":%q}`, base, page.Cursor)); result.Error == nil || result.Error.Code != "invalid_cursor" {
		t.Fatalf("cursor generation = %+v", result)
	}
	page = call(base + `}`)
	if page.Error != nil || page.Cursor == "" {
		t.Fatalf("new cursor = %+v", page)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica_coverage SET list_observed_at=statement_timestamp() WHERE account_id=$1 AND resource=$2`, e.ids[first], replica.Products.Name); err != nil {
		t.Fatal(err)
	}
	if result := call(fmt.Sprintf(`%s,"cursor":%q}`, base, page.Cursor)); result.Error == nil || result.Error.Code != "invalid_cursor" {
		t.Fatalf("related coverage generation = %+v", result)
	}
	if denied := readMCP(t, g, partner.Token, base+`}`); denied.Error == nil || denied.Error.Code != "permission_denied" {
		t.Fatalf("related module = %+v", denied)
	}
	if result := readMCP(t, g, partner.Token, `{"entity":"orders","fields":["id"]}`); result.Error != nil || len(result.Rows) != 1 {
		t.Fatalf("fixed filter = %+v", result)
	}
	if refused := readMCP(t, g, partner.Token, `{"entity":"orders","fields":["id"],"where":[{"field":"status","operator":"eq","values":["approved"]}]}`); refused.Error == nil || refused.Error.Code != "fixed_filter_override" {
		t.Fatalf("fixed override = %+v", refused)
	}
	for _, tc := range []struct{ args, path string }{
		{`{"entity":"orders","fields":["id"],"include":[{"relation":"items","fields":["quantity","bad_field"],"limit":3}]}`, "include[0].fields[1]"},
		{`{"fields":["id"],"include":[{"relation":"items","fields":["quantity",2],"limit":3}],"entity":"orders"}`, "include[0].fields[1]"},
		{`{"entity":"orders","fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limits":3}]}`, "include[0].limits"},
		{`{"entity":"orders","id":42,"fields":["id"]}`, "accounts"},
		{`{"entity":"unknown","fields":["id"]}`, "entity"},
	} {
		got := readMCP(t, g, partner.Token, tc.args)
		entity := "orders"
		if tc.path == "entity" {
			entity = "unknown"
		}
		if got.Error == nil || got.Error.Code != "invalid_arguments" || !strings.HasPrefix(got.Error.Message, "Entity "+entity+", "+tc.path+".") {
			t.Fatalf("%s = %+v", tc.path, got)
		}
		if tc.path == "entity" && !strings.Contains(got.Error.Message, "Allowed values are orders, order_items.") {
			t.Fatalf("entity choices = %+v", got)
		}
	}
	badRelation := readMCP(t, g, partner.Token, `{"entity":"orders","fields":["id"],"include":[{"relation":"missing"}]}`)
	if badRelation.Error == nil || badRelation.Error.Code != "invalid_arguments" {
		t.Fatalf("unknown relation = %+v", badRelation)
	}
	_, list, found := strings.Cut(badRelation.Error.Message, "Allowed values are ")
	choices := strings.Split(strings.TrimSuffix(list, "."), ", ")
	if !found || !slices.Contains(choices, "items") || slices.Contains(choices, "customer") {
		t.Fatalf("granted relation choices = %+v", badRelation)
	}
	compact := listMCPSchemas(t, g, partner.Token)["read"].InputSchema
	if !slices.Equal(compact.Properties["entity"].Enum, []any{"orders", "order_items"}) {
		t.Fatal("compact read schema includes entities outside the grant")
	}
	discovered := describeMCPArguments(t, g, partner.Token, `{"entity":"orders"}`)
	items := describeMCPArguments(t, g, partner.Token, `{"entity":"orders","relation":["items"]}`)
	if discovered.Relations["items"].Target != "order_items" || discovered.Relations["customer"].Target != "" || items.Relations["product"].Target != "" {
		t.Fatal("describe returned incorrect relation grants")
	}

	for _, tc := range []struct{ args, code, message string }{
		{`{"entity":"orders","accounts":[],"fields":["id"]}`, "invalid_arguments", "Select at least one account"},
		{`{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"include":[{"relation":"items","fields":["quantity"]}]}`, "query_limit", "The row budget is 100. Set include[0].limit to 7 or less."},
		{`{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"limit":26}`, "query_limit", "limit must be from 1 to 25"},
		{`{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limit":9}]}`, "query_limit", "The row budget is 100. Set include[0].limit to 7 or less."},
		{`{"entity":"orders","accounts":["empresa_01"],"id":42,"fields":["id"],"where":[{"field":"id","operator":"eq","values":[43]}]}`, "not_found", "No record matches the ID and filters"},
		{`{"entity":"orders","accounts":["empresa_01"],"fields":["olist_updated_at"]}`, "invalid_arguments", "fields[0]"},
	} {
		got := call(tc.args)
		if got.Error == nil || got.Error.Code != tc.code || !strings.Contains(got.Error.Message, tc.message) {
			t.Fatalf("%s returned %+v, want %s with %q", tc.args, got, tc.code, tc.message)
		}
	}
	hidden := readMCP(t, g, partner.Token, `{"entity":"orders","accounts":["empresa_01"],"id":43,"fields":["id"]}`)
	if hidden.Error == nil || hidden.Error.Code != "not_found" || strings.Contains(hidden.Error.Message, "filter") {
		t.Fatalf("fixed filter was exposed: %+v", hidden)
	}
	total := call(`{"entity":"orders","accounts":["empresa_01"],"sum":["amount"]}`)
	if total.Error != nil || total.HasMore || len(total.Rows) != 1 || !strings.Contains(string(total.Rows[0].Data), `"amount":"101.00"`) {
		t.Fatalf("money sum = %+v", total)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.contacts SET name=repeat('x',70000) WHERE account_id=$1 AND olist_id=7`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	if large := call(`{"entity":"contacts","accounts":["empresa_01"],"id":7,"fields":["name"]}`); large.Error == nil || large.Error.Code != "response_too_large" || len(large.Rows) != 0 {
		t.Fatalf("encoded response limit = %+v", large)
	}
	if got := e.olist.callCount(); got != before {
		t.Fatalf("warm reads made %d upstream calls", got-before)
	}
}

func TestTypedMCPReadThrough(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	e.olist.contractOrders, e.olist.contractContactsProducts = true, true
	slug := companies[0]
	g := e.start()
	g.authorize(slug)
	call := func(args string) typedReadResult { return readMCP(t, g, e.serviceToken, args) }
	before := e.olist.callCount()
	coldList := call(`{"entity":"orders","accounts":["empresa_01"],"fields":["id"]}`)
	if coldList.Error == nil || coldList.Error.Code != "data_not_ready" || coldList.Error.RetryAfter <= 0 || len(coldList.Rows) != 0 || e.olist.callCount() != before {
		t.Fatalf("cold list = %+v", coldList)
	}
	coldSum := call(`{"entity":"orders","accounts":["empresa_01"],"sum":["amount"]}`)
	if coldSum.Error == nil || coldSum.Error.Code != "data_not_ready" || coldSum.Error.RetryAfter <= 0 ||
		!strings.Contains(coldSum.Error.Message, "sum of amount") || strings.Contains(coldSum.Error.Message, "known ID") {
		t.Fatalf("cold sum = %+v", coldSum)
	}
	var jobs int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM jobs WHERE account_id=$1 AND kind='sync-orders'`, e.ids[slug]).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("expected durable order demand, count %d: %v", jobs, err)
	}
	for _, test := range []struct{ entity, field string }{{"orders", "order_number"}, {"contacts", "name"}, {"products", "description"}} {
		entity := test.entity
		args := fmt.Sprintf(`{"entity":%q,"accounts":["empresa_01"],"id":1,"fields":["id",%q]}`, entity, test.field)
		before = e.olist.callCount()
		cold := call(args)
		if cold.Error != nil || len(cold.Rows) != 1 || e.olist.callCount() != before+1 {
			t.Fatalf("cold %s = %+v, calls %d", entity, cold, e.olist.callCount()-before)
		}
		warm := call(args)
		if !reflect.DeepEqual(warm, cold) || e.olist.callCount() != before+1 {
			t.Fatalf("warm %s = %+v, cold = %+v, calls = %d", entity, warm, cold, e.olist.callCount()-before)
		}
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders SET detail_checked_at=statement_timestamp()-interval '1 day' WHERE account_id=$1 AND olist_id=1`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	before = e.olist.callCount()
	if got := call(`{"entity":"orders","accounts":["empresa_01"],"id":1,"fields":["id"]}`); got.Error != nil || len(got.Rows) != 1 || e.olist.callCount() != before+1 {
		t.Fatalf("old known ID = %+v, calls = %d", got, e.olist.callCount()-before)
	}
}

func TestTypedMCPInvoiceURL(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	slug := companies[0]
	seedMCP(t, e, slug, 100, "North")
	actor := admin.Actor{}
	client, err := e.creds.Create(t.Context(), actor, "Invoice reader")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, client.Token)
	grants := []storage.ModuleGrant{{Scope: catalog.ParseScope("orders:read")}, {Scope: catalog.ParseScope("invoices:read")}}
	if err := e.creds.SetPermissions(t.Context(), actor, client.Credential.ID, []string{slug}, grants); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(slug)
	before := e.olist.callCount()
	got := readMCP(t, g, client.Token, `{"entity":"orders","accounts":["empresa_01"],"id":42,"fields":["id"],"include":[{"relation":"invoice","fields":["document_url"]}]}`)
	if got.Error != nil || len(got.Rows) != 1 || !strings.Contains(string(got.Rows[0].Data), `/v1/notas/9/comprovante?contas=empresa_01`) || e.olist.callCount() != before {
		t.Fatalf("invoice relation = %+v", got)
	}
}

func TestTypedMCPStatementTimeout(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	slug := companies[0]
	seedMCP(t, e, slug, 100, "North")
	g := e.start()
	g.authorize(slug)
	tx, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context())
	if _, err := tx.Exec(t.Context(), `LOCK TABLE replica.orders IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	got := readMCP(t, g, e.serviceToken, `{"entity":"orders","accounts":["empresa_01"],"id":42,"fields":["id"]}`)
	if got.Error == nil || got.Error.Code != "query_limit" || len(got.Rows) != 0 || time.Since(started) >= query.ReadTimeout {
		t.Fatalf("statement timeout = %+v after %s", got, time.Since(started))
	}
}

func TestTypedMCPUpstreamAttemptCap(t *testing.T) {
	e := newEnv(t, map[string]string{
		"GATEWAY_MCP_ORIGIN": mcpTestOrigin, "GATEWAY_RETRY_ATTEMPTS": "8",
		"GATEWAY_RETRY_BASE_DELAY": "5ms", "GATEWAY_RETRY_MAX_DELAY": "10ms",
		"GATEWAY_BUDGET_BURST": "4",
	})
	e.database.MaxConns = 1
	slug := companies[0]
	g := e.start()
	g.authorize(slug)
	faults := make([]fault, query.MaxReadLoads+1)
	for i := range faults {
		faults[i].status = http.StatusServiceUnavailable
	}
	e.olist.script(slug, faults...)
	before := e.olist.callCount()
	result := readMCP(t, g, e.serviceToken, `{"entity":"orders","accounts":["empresa_01"],"id":42,"fields":["id"]}`)
	if result.Error == nil || result.Error.Code != "query_limit" || len(result.Rows) != 0 || e.olist.callCount()-before != query.MaxReadLoads {
		t.Fatalf("attempt cap = %+v, calls = %d", result, e.olist.callCount()-before)
	}
}

func TestTypedMCPRequestDeadline(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	slug := companies[0]
	g := e.start()
	g.authorize(slug)
	e.olist.script(slug, fault{hang: true})
	before := e.olist.callCount()
	started := time.Now()
	result := readMCP(t, g, e.serviceToken, `{"entity":"orders","accounts":["empresa_01"],"id":42,"fields":["id"]}`)
	if result.Error == nil || result.Error.Code != "query_timeout" || len(result.Rows) != 0 ||
		e.olist.callCount()-before != 1 || time.Since(started) >= query.ReadTimeout+3*time.Second {
		t.Fatalf("request deadline = %+v, calls = %d, elapsed = %s", result, e.olist.callCount()-before, time.Since(started))
	}
}

func TestTypedMCPListWithOldChildDetails(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	slug := companies[0]
	seedMCP(t, e, slug, 100, "North")
	g := e.start()
	g.authorize(slug)
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders SET detail_checked_at=statement_timestamp()-interval '1 day' WHERE account_id=$1`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	before := e.olist.callCount()
	const args = `{"entity":"orders","accounts":["empresa_01"],"fields":["id","status","amount"],"include":[{"relation":"items","fields":["quantity","unit_price"],"limit":3}],"limit":1}`
	got := readMCP(t, g, e.serviceToken, args)
	if got.Error != nil || len(got.Rows) != 1 || got.Cursor == "" || !strings.Contains(string(got.Rows[0].Data), `"quantity":"2"`) {
		t.Fatalf("list with old child details = %+v", got)
	}
	for _, state := range []struct{ name, assignment string }{
		{"pending", "detail_pending=true"},
		{"absent", "detail_pending=false, detail=NULL, detail_checked_at=NULL"},
	} {
		t.Run(state.name, func(t *testing.T) {
			if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders SET `+state.assignment+` WHERE account_id=$1 AND olist_id=43`, e.ids[slug]); err != nil {
				t.Fatal(err)
			}
			got := readMCP(t, g, e.serviceToken, args)
			if got.Error == nil || got.Error.Code != "data_not_ready" || len(got.Rows) != 0 {
				t.Fatalf("list with %s detail outside the requested page = %+v", state.name, got)
			}
		})
	}
	if got := e.olist.callCount(); got != before {
		t.Fatalf("list reads made %d upstream calls", got-before)
	}
}

func TestTypedMCPListObservations(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	slug := companies[0]
	seedReadParity(t, e, slug, replica.Registry())
	g := e.start()
	g.authorize(slug)
	for _, sql := range []string{
		`UPDATE replica.orders SET detail_checked_at=now()-interval '30 minutes' WHERE account_id=$1`,
		`UPDATE replica.contacts SET name='Fixture customer',detail_checked_at=now()-interval '30 minutes' WHERE account_id=$1`,
		`UPDATE replica.service_orders SET equipment='Fixture equipment',detail_checked_at=now()-interval '30 minutes' WHERE account_id=$1`,
		`UPDATE replica.products SET brand='Fixture brand',detail_checked_at=now()-interval '30 minutes' WHERE account_id=$1`,
		`UPDATE replica.receivables SET receipts_checked_at=now()-interval '30 minutes' WHERE account_id=$1`,
	} {
		if _, err := e.pool.Exec(t.Context(), sql, e.ids[slug]); err != nil {
			t.Fatal(err)
		}
	}
	before := e.olist.callCount()
	const reference = `{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"include":[{"relation":"customer","fields":["name"]}],"limit":1}`
	const nested = `{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"include":[{"relation":"items","fields":["quantity"],"limit":1,"include":[{"relation":"product","fields":["brand"]}]}],"limit":1}`
	const product = `{"entity":"products","accounts":["empresa_01"],"fields":["brand"],"limit":1`
	const receipts = `{"entity":"receivables","accounts":["empresa_01"],"fields":["id"],"limit":1,"include":[{"relation":"receipts","fields":["id"],"limit":1}]}`
	for _, tc := range []struct{ name, args, want string }{
		{"reference", reference, `"name":"Fixture customer"`},
		{"service order detail", `{"entity":"service_orders","accounts":["empresa_01"],"fields":["equipment"],"limit":1}`, `"equipment":"Fixture equipment"`},
		{"detail without include", product + `}`, `"brand":"Fixture brand"`},
		{"nested detail", nested, `"brand":"Fixture brand"`},
		{"detail with include", product + `,"include":[{"relation":"kit_items","fields":["quantity"],"limit":1}]}`, `"brand":"Fixture brand"`},
		{"receipts at 30 minutes", receipts, `"receipts":{"rows":[`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := readMCP(t, g, e.serviceToken, tc.args)
			if got.Error != nil || len(got.Rows) != 1 || !strings.Contains(string(got.Rows[0].Data), tc.want) {
				t.Fatalf("list = %+v, want %s", got, tc.want)
			}
		})
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.products SET detail_pending=true WHERE account_id=$1`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.receivables SET receipts_checked_at=now()-interval '2 hours' WHERE account_id=$1`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{nested, product + `}`, product + `,"include":[{"relation":"kit_items","fields":["quantity"],"limit":1}]}`} {
		got := readMCP(t, g, e.serviceToken, args)
		if got.Error == nil || got.Error.Code != "data_not_ready" || len(got.Rows) != 0 {
			t.Fatalf("list without a complete observation = %+v for %s", got, args)
		}
	}
	if got := readMCP(t, g, e.serviceToken, receipts); got.Error == nil || got.Error.Code != "data_not_ready" || !strings.Contains(got.Error.Message, "relation receipts") || len(got.Rows) != 0 {
		t.Fatalf("receipts at 2 hours = %+v, want data_not_ready", got)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.service_orders SET detail_pending=true WHERE account_id=$1`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	if got := readMCP(t, g, e.serviceToken, `{"entity":"service_orders","accounts":["empresa_01"],"sum":["service_total"]}`); got.Error == nil || got.Error.Code != "data_not_ready" || !strings.Contains(got.Error.Message, "sum of service_total") {
		t.Fatalf("pending aggregate did not name the measure: %+v", got)
	}
	if got := readMCP(t, g, e.serviceToken, product+`}`); got.Error == nil || !strings.Contains(got.Error.Message, "field brand") {
		t.Fatalf("pending product detail did not name the field: %+v", got)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders SET detail_pending=true WHERE account_id=$1`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	if got := readMCP(t, g, e.serviceToken, reference); got.Error != nil || len(got.Rows) != 1 || !strings.Contains(string(got.Rows[0].Data), `"name":"Fixture customer"`) {
		t.Fatalf("reference from a list row with pending detail = %+v", got)
	}
	for _, match := range []string{"false", "true"} {
		args := `{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"include":[{"relation":"deposit","fields":["id"],"match":` + match + `}],"limit":1}`
		for _, pending := range []bool{true, false} {
			if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders SET detail_pending=$2,
 deposit_id=CASE WHEN $2 THEN NULL ELSE (SELECT id FROM replica.deposits WHERE account_id=$1 AND olist_id=1) END
 WHERE account_id=$1`, e.ids[slug], pending); err != nil {
				t.Fatal(err)
			}
			got := readMCP(t, g, e.serviceToken, args)
			if pending {
				if got.Error == nil || got.Error.Code != "data_not_ready" || len(got.Rows) != 0 {
					t.Errorf("pending deposit with match=%s = %+v", match, got)
				}
			} else if got.Error != nil || len(got.Rows) != 1 || !strings.Contains(string(got.Rows[0].Data), `"deposit":{"id":1}`) {
				t.Errorf("loaded deposit with match=%s = %+v", match, got)
			}
		}
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.invoices SET detail_pending=true,payment_type_id=NULL WHERE account_id=$1`, e.ids[slug]); err != nil {
		t.Fatal(err)
	}
	for _, match := range []string{"false", "true"} {
		args := `{"entity":"invoices","accounts":["empresa_01"],"fields":["id"],"include":[{"relation":"payment_type","fields":["id"],"match":` + match + `}],"limit":1}`
		got := readMCP(t, g, e.serviceToken, args)
		if got.Error == nil || got.Error.Code != "data_not_ready" || len(got.Rows) != 0 {
			t.Errorf("pending invoice payment type with match=%s = %+v, want data_not_ready", match, got)
		}
	}
	if got := e.olist.callCount(); got != before {
		t.Fatalf("list reads made %d upstream calls", got-before)
	}
}

type childPage struct {
	Rows    []map[string]any `json:"rows"`
	HasMore *bool            `json:"has_more"`
}

func readChildPage(t *testing.T, row map[string]any, relation string) childPage {
	t.Helper()
	data, err := json.Marshal(row[relation])
	if err != nil {
		t.Fatal(err)
	}
	var page childPage
	if err := json.Unmarshal(data, &page); err != nil || page.Rows == nil || page.HasMore == nil {
		t.Fatalf("invalid %s page: %s", relation, data)
	}
	return page
}
