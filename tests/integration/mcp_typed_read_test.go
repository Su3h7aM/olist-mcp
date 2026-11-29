//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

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
	if page.Error != nil || len(page.Rows) != 1 || page.Cursor == "" || !strings.Contains(string(page.Rows[0].Data), "North sku") {
		t.Fatalf("first page = %+v", page)
	}
	next := call(fmt.Sprintf(`%s,"cursor":%q}`, base, page.Cursor))
	if next.Error != nil || len(next.Rows) != 1 || next.Cursor != "" || !strings.Contains(string(next.Rows[0].Data), `"id":43`) {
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
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica_coverage SET list_observed_at=statement_timestamp() WHERE account_id=$1 AND resource=$2`, e.ids[first], replica.Orders.Name); err != nil {
		t.Fatal(err)
	}
	if result := call(fmt.Sprintf(`%s,"cursor":%q}`, base, page.Cursor)); result.Error == nil || result.Error.Code != "invalid_cursor" {
		t.Fatalf("cursor generation = %+v", result)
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
	res := sendMCP(t, g, partner.Token, "tools/list", "", `{}`)
	var listed struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema json.RawMessage
			}
		}
	}
	if err := json.Unmarshal([]byte(res.body), &listed); err != nil {
		t.Fatal(err)
	}
	var discovered json.RawMessage
	for _, tool := range listed.Result.Tools {
		if tool.Name == "read" {
			discovered = tool.InputSchema
		}
	}
	if !strings.Contains(string(discovered), `"orders"`) || strings.Contains(string(discovered), `"product"`) || strings.Contains(string(discovered), `"contacts"`) || !strings.Contains(string(discovered), `"items"`) {
		t.Fatalf("discovery grants = %s", discovered)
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
	var jobs int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM jobs WHERE account_id=$1 AND kind='sync-orders'`, e.ids[slug]).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("expected durable order demand, count %d: %v", jobs, err)
	}
	for _, entity := range []string{"orders", "contacts", "products"} {
		args := fmt.Sprintf(`{"entity":%q,"accounts":["empresa_01"],"id":1,"fields":["id"]}`, entity)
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
}
