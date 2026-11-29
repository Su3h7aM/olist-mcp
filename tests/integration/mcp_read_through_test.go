//go:build integration

package integration

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestMCPReadThrough(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin, "GATEWAY_UPSTREAM_TIMEOUT": "100ms"})
	e.olist.contractOrders, e.olist.contractContactsProducts = true, true
	first, second := companies[0], companies[1]
	actor := admin.Actor{}
	partner, err := e.creds.Create(t.Context(), actor, "filtered MCP partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, partner.Token)
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first}, []storage.ModuleGrant{
		{Scope: catalog.ParseScope("contacts:read"), FixedFilters: map[string]map[string][]string{replica.ListContacts: {"idVendedor": {"2"}}}},
	}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	call := func(token, name, args string) (response, mcpResponse) {
		t.Helper()
		res := sendMCP(t, g, token, "tools/call", name, args)
		for _, internal := range []string{`"coverage"`, `"initial_load_done"`, `"read_source"`, `"sync_failed"`, "replica", "predicate"} {
			if strings.Contains(res.body, internal) {
				t.Fatalf("%s exposed %q in %s", name, internal, res.body)
			}
		}
		return res, parseMCP(t, res)
	}
	filtered, page := call(partner.Token, "search_contacts", `{}`)
	if page.IsError || len(page.Data.Accounts) != 1 || len(page.Data.Accounts[0].Rows) != 1 || page.Data.Accounts[0].Rows[0]["id"] != 2.0 {
		t.Fatalf("fixed seller filter returned %s", filtered.body)
	}
	firstCalls := e.olist.callsOf(first)
	params, _ := url.ParseQuery(firstCalls[len(firstCalls)-1].query)
	if params.Get("idVendedor") != "2" {
		t.Fatalf("ERP parameters = %v", params)
	}
	before := e.olist.callCount()
	_, denied := call(partner.Token, "get_product", `{"account":"empresa_01","id":2}`)
	if !denied.IsError || e.olist.callCount() != before {
		t.Fatal("a request without the Products module reached Olist")
	}
	_, counted := call(e.serviceToken, "count_products", `{"accounts":["empresa_02"]}`)
	if counted.IsError || len(counted.Data.Accounts) != 1 || len(counted.Data.Accounts[0].Rows) != 1 || counted.Data.Accounts[0].Rows[0]["count"] != 2.0 {
		t.Fatalf("cold count = %+v", counted)
	}
	secondCalls := e.olist.callsOf(second)
	if got := secondCalls[len(secondCalls)-1].query; got != "limit=1&offset=0" {
		t.Fatalf("count used unsupported pagination %q", got)
	}
	before = e.olist.callCount()
	if mirror := g.get(first, "/pedidos"); mirror.status != http.StatusOK || e.olist.callCount() != before+1 {
		t.Fatalf("cold mirror list = %d %s", mirror.status, mirror.body)
	}
	state, err := admin.NewSync(e.store).Status(t.Context(), time.Now())
	if err != nil || len(state) == 0 || state[0].Account.Slug != first {
		t.Fatalf("Sync state = %+v, %v", state, err)
	}
	covered := state[0].Resources[0]
	if covered.Resource != replica.Orders.Name || !covered.ListComplete || covered.DetailsComplete || covered.LastSync == nil {
		t.Fatalf("list completion with details pending: %+v", covered)
	}
	before = e.olist.callCount()
	_, page = call(e.serviceToken, "search_orders", `{"accounts":["empresa_01"],"page_size":1}`)
	if page.IsError || page.Data.Complete || len(page.Data.Accounts) != 1 || page.Data.Accounts[0].NextID != 1 || e.olist.callCount() != before {
		t.Fatalf("completed list with a next page = %+v", page)
	}
	for _, slug := range []string{first, second} {
		before = e.olist.callCount()
		res, detail := call(e.serviceToken, "get_order", fmt.Sprintf(`{"account":%q,"id":1}`, slug))
		if detail.IsError || len(detail.Data.Accounts) != 1 || len(detail.Data.Accounts[0].Rows) != 1 || e.olist.callCount() != before+1 {
			t.Fatalf("missing detail in %s returned %s", slug, res.body)
		}
		if mirror := g.get(slug, "/pedidos/1"); mirror.status != http.StatusOK || e.olist.callCount() != before+1 {
			t.Fatalf("shared stored detail in %s returned %d %s", slug, mirror.status, mirror.body)
		}
		if !strings.Contains(res.body, slug) || strings.Contains(res.body, map[string]string{first: second, second: first}[slug]) {
			t.Fatalf("detail scope = %s", res.body)
		}
	}
	assertReadError := func(name, args, code string, wait int64) {
		t.Helper()
		res, got := call(e.serviceToken, name, args)
		if !got.IsError || got.Data.Complete || len(got.Data.Accounts) != 1 || len(got.Data.Accounts[0].Rows) != 0 ||
			got.Data.Accounts[0].Error == nil || got.Data.Accounts[0].Error.Code != code || got.Data.Accounts[0].Error.RetryAfter != wait {
			t.Fatalf("wanted %s with retry %d, got %s", code, wait, res.body)
		}
	}
	assertReadError("get_order", `{"account":"empresa_01","id":999}`, "not_found", 0)
	e.olist.script(first, fault{status: http.StatusTooManyRequests, headers: map[string]string{"Retry-After": "60"}})
	assertReadError("get_order", `{"account":"empresa_01","id":999}`, "rate_limited", 60)
	e.olist.script(second, fault{hang: true}, fault{hang: true}, fault{hang: true})
	assertReadError("get_product", `{"account":"empresa_02","id":1}`, "erp_timeout", 0)
	g.stop()
	logs, err := e.store.ListAccessLogs(t.Context(), storage.AccessLogFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, log := range logs {
		if log.RequestID == filtered.header.Get("X-Request-Id") {
			if log.ReadSource != proxy.SourceReadThrough || log.ReadThroughs != 1 || log.Attempts != 1 {
				t.Fatalf("read-through access log = %+v", log)
			}
			return
		}
	}
	t.Fatal("missing read-through access log")
}
