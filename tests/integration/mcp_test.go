//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const mcpTestOrigin = "https://api.example.test"

type mcpResponse struct {
	Tools []struct {
		Name        string
		Title       string
		Description string
		Annotations struct{ ReadOnlyHint bool }
	}
	IsError bool
	Content []struct{ Text string }
	Data    struct {
		Complete bool
		Accounts []struct {
			Account   string
			Complete  bool
			Filters   map[string][]string
			Rows      []map[string]any
			Truncated bool
			NextID    int64 `json:"next_after_id"`
			Error     *struct {
				Code       string
				Message    string
				RetryAfter int64 `json:"retry_after_seconds"`
			}
		}
	} `json:"structuredContent"`
}

func TestGatewayMCP(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.database.MaxConns = 1
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	actor := admin.Actor{}
	partner, err := e.creds.Create(t.Context(), actor, "mcp-partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, partner.Token)
	grants := []storage.ModuleGrant{
		filteredGrant("", replica.ListOrders, map[string][]string{"situacao": {"3"}}),
		filteredGrant("", replica.ListProducts, map[string][]string{"idListaPreco": {"123"}}),
	}
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first}, grants); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	upstreamBefore := e.olist.callCount()
	if got := g.send(request{method: http.MethodPost, url: g.api + "/mcp/"}); got.status != http.StatusNotFound {
		t.Fatalf("MCP path suffix got HTTP %d", got.status)
	}
	testMCPCoverageScope(t, e, first, second)
	contactTitles := map[string]string{
		"search_contacts": "Search Contacts",
		"count_contacts":  "Count Contacts",
		"get_contact":     "Get Contact",
	}
	list := func(token string, expected ...string) {
		t.Helper()
		res := sendMCP(t, g, token, "tools/list", "", `{}`)
		result := parseMCP(t, res)
		var names []string
		for _, tool := range result.Tools {
			if !tool.Annotations.ReadOnlyHint {
				t.Errorf("tool %s lacks readOnlyHint", tool.Name)
			}
			if title, ok := contactTitles[tool.Name]; ok {
				if tool.Title != title || !strings.Contains(tool.Description, "tipos") {
					t.Errorf("tool %s returned title %q and description %q", tool.Name, tool.Title, tool.Description)
				}
			}
			names = append(names, tool.Name)
		}
		if !reflect.DeepEqual(names, expected) || res.header.Get("Mcp-Session-Id") != "" {
			t.Fatalf("tool list = %v, want %v", names, expected)
		}
	}
	list(partner.Token, "count_products", "get_order", "get_product", "orders_for_customer", "orders_for_product", "search_orders", "search_products", "summarize_orders")
	list(e.serviceToken, "count_contacts", "count_products", "get_contact", "get_order", "get_product", "orders_for_customer",
		"orders_for_product", "search_contacts", "search_orders", "search_products", "summarize_orders")
	call := func(token, tool, args string) response {
		t.Helper()
		return sendMCP(t, g, token, "tools/call", tool, args)
	}
	denied := call(partner.Token, "get_contact", `{"account":"empresa_01","id":42}`)
	unknown := call(partner.Token, "unknown_tool", `{}`)
	if !parseMCP(t, denied).IsError || denied.body != unknown.body {
		t.Fatal("unavailable tools have different responses")
	}
	denied = call(partner.Token, "search_orders", `{"accounts":["empresa_02"]}`)
	unknown = call(partner.Token, "search_orders", `{"accounts":["empresa_99"]}`)
	if !parseMCP(t, denied).IsError || denied.body != unknown.body {
		t.Fatal("unavailable accounts have different responses")
	}
	for _, args := range []string{`{"status_code":3}`, `{"page_size":26}`, `{"after_id":{"empresa_02":4}}`} {
		if !parseMCP(t, call(partner.Token, "search_orders", args)).IsError {
			t.Errorf("accepted invalid search arguments %s", args)
		}
	}
	filteredResponse := call(partner.Token, "search_orders", `{}`)
	filtered := parseMCP(t, filteredResponse)
	if !filtered.Data.Complete || len(filtered.Data.Accounts) != 1 {
		t.Fatalf("wrong filtered scope: %s", filteredResponse.body)
	}
	firstPage := filtered.Data.Accounts[0]
	if firstPage.Account != first || len(firstPage.Rows) != 1 || strings.Contains(filteredResponse.body, `"coverage"`) ||
		firstPage.Rows[0]["numeroPedido"] != float64(100) || firstPage.Rows[0]["situacao"] != "approved" ||
		!reflect.DeepEqual(firstPage.Filters["situacao"], []string{"approved"}) {
		t.Fatalf("wrong filtered page: %s", filteredResponse.body)
	}
	for _, tc := range []struct {
		tool, args, field string
		want              [2]any
		complete          bool
	}{
		{"orders_for_customer", `{"accounts":["empresa_01","empresa_02"],"customer_id":7}`, "numeroPedido", [2]any{100.0, 200.0}, true},
		{"orders_for_product", `{"accounts":["empresa_01","empresa_02"],"product_id":3}`, "numeroPedido", [2]any{100.0, 200.0}, true},
		{"summarize_orders", `{"accounts":["empresa_01","empresa_02"]}`, "total_value", [2]any{101.0, 201.0}, true},
		{"count_contacts", `{"accounts":["empresa_01","empresa_02"]}`, "count", [2]any{1.0, 1.0}, true},
		{"count_products", `{"accounts":["empresa_01","empresa_02"]}`, "count", [2]any{1.0, 1.0}, true},
		{"search_contacts", `{"accounts":["empresa_01","empresa_02"],"name_contains":"customer"}`, "nome", [2]any{"North customer", "South customer"}, true},
		{"search_products", `{"accounts":["empresa_01","empresa_02"]}`, "sku", [2]any{"North sku", "South sku"}, true},
	} {
		res := call(e.serviceToken, tc.tool, tc.args)
		got := parseMCP(t, res)
		if got.IsError || len(got.Data.Accounts) != 2 || got.Data.Complete != tc.complete {
			t.Fatalf("%s returned %s", tc.tool, res.body)
		}
		for index, account := range got.Data.Accounts {
			if account.Account != companies[index] || len(account.Rows) != 1 || account.Rows[0][tc.field] != tc.want[index] {
				t.Fatalf("%s mixed account rows: %s", tc.tool, res.body)
			}
		}
	}
	for _, tc := range []struct {
		tool         string
		id           int
		field, label string
	}{
		{"get_order", 42, "situacao", "approved"},
		{"get_contact", 7, "tipoPessoa", "legal_entity"},
		{"get_product", 3, "tipo", "simple"},
	} {
		res := call(e.serviceToken, tc.tool, fmt.Sprintf(`{"account":%q,"id":%d}`, first, tc.id))
		got := parseMCP(t, res)
		if got.IsError || len(got.Data.Accounts) != 1 || len(got.Data.Accounts[0].Rows) != 1 ||
			got.Data.Accounts[0].Rows[0][tc.field] != tc.label || strings.Contains(res.body, "South") {
			t.Fatalf("%s returned %s", tc.tool, res.body)
		}
	}
	res := call(e.serviceToken, "search_orders", `{"accounts":["empresa_01"],"page_size":1}`)
	page := parseMCP(t, res)
	if page.Data.Complete || len(page.Data.Accounts) != 1 || page.Data.Accounts[0].NextID != 42 {
		t.Fatalf("first page returned %s", res.body)
	}
	res = call(e.serviceToken, "search_orders", `{"accounts":["empresa_01"],"page_size":1,"after_id":{"empresa_01":42}}`)
	page = parseMCP(t, res)
	if !page.Data.Complete || len(page.Data.Accounts) != 1 || len(page.Data.Accounts[0].Rows) != 1 ||
		page.Data.Accounts[0].Rows[0]["id"] != 43.0 || page.Data.Accounts[0].NextID != 0 {
		t.Fatalf("second page returned %s", res.body)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.orders SET detail=detail||jsonb_build_object('observacoes',repeat('x',40000))
 WHERE account_id=$1 AND olist_id=42`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	res = call(e.serviceToken, "get_order", `{"account":"empresa_01","id":42}`)
	page = parseMCP(t, res)
	if page.Data.Complete || len(page.Data.Accounts) != 1 || !page.Data.Accounts[0].Truncated || len(page.Data.Accounts[0].Rows) != 0 {
		t.Fatalf("large detail was not bounded (response bytes %d)", len(res.body))
	}
	const wideID int64 = 9007199254740993
	wideDetail := fmt.Sprintf(`{"id":%d,"numeroPedido":11}`, wideID)
	if err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
		revision, err := replica.ReserveOrderRevision(t.Context(), tx)
		if err != nil {
			return err
		}
		return replica.StoreOrderDetail(t.Context(), tx, e.ids[first], wideID, revision, []byte(wideDetail))
	}); err != nil {
		t.Fatal(err)
	}
	res = call(e.serviceToken, "get_order", fmt.Sprintf(`{"account":%q,"id":%d}`, first, wideID))
	page = parseMCP(t, res)
	if page.IsError || len(page.Data.Accounts) != 1 || len(page.Data.Accounts[0].Rows) != 1 ||
		!strings.Contains(res.body, fmt.Sprintf(`"id":%d`, wideID)) {
		t.Fatalf("order ID did not survive JSON decoding: %s", res.body)
	}
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first}, nil); err != nil {
		t.Fatal(err)
	}
	list(partner.Token)
	if err := e.creds.Revoke(t.Context(), actor, partner.Credential.ID); err != nil {
		t.Fatal(err)
	}
	e.assertError(sendMCP(t, g, partner.Token, "tools/list", "", `{}`), http.StatusUnauthorized, "unauthorized")
	if got := e.olist.callCount(); got != upstreamBefore {
		t.Fatalf("MCP reached Olist %d times", got-upstreamBefore)
	}
	g.stop()
	rows, err := e.store.ListAccessLogs(t.Context(), storage.AccessLogFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, row := range rows {
		if row.RequestID == filteredResponse.header.Get("X-Request-Id") {
			found = true
			if row.Path != "/mcp" || row.CredentialID == nil || *row.CredentialID != partner.Credential.ID ||
				row.OperationID != replica.ListOrders || row.AccountSlug != first || row.ClientIP != "192.0.2.10" ||
				row.Attempts != 0 || !reflect.DeepEqual(row.FixedFilters["situacao"], []string{"3"}) || row.QueryString != "" {
				t.Error("MCP access log has wrong scope or filters")
			}
		}
	}
	if !found {
		t.Fatal("MCP call is missing from access log")
	}
	logged, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	e.assertNoSecretsIn("MCP access log", string(logged), "North customer", "South customer", "North sku", "South sku")
	e.assertNoSecretsIn("MCP request log", e.logs.String(), "North customer", "South customer", "North sku", "South sku")
}

func seedMCP(t *testing.T, e *env, slug string, number int, name string) {
	t.Helper()
	ctx := t.Context()
	account := e.ids[slug]
	revision, err := replica.ReserveOrderRevision(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	detailRevision, err := replica.ReserveOrderRevision(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	list := fmt.Sprintf(`{"itens":[{"id":42,"numeroPedido":%d,"situacao":3,"valor":%d,"cliente":{"id":7}},
 {"id":43,"numeroPedido":%d,"situacao":1,"valor":1}],"paginacao":{"limit":100,"offset":0,"total":2}}`, number, number, number+1)
	page, err := replica.DecodeOrderPage([]byte(list), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		if _, err := replica.StartOrderSweep(ctx, tx, account, revision, false); err != nil {
			return err
		}
		if err := replica.StoreOrderPage(ctx, tx, account, page, revision, revision, false); err != nil {
			return err
		}
		if err := replica.CompleteOrderSweep(ctx, tx, account, revision, 2, false); err != nil {
			return err
		}
		for _, row := range []struct {
			resource replica.Resource
			data     string
		}{
			{replica.Contacts, fmt.Sprintf(`{"id":7,"nome":%q,"tipoPessoa":"J","situacao":"B"}`, name+" customer")},
			{replica.Products, fmt.Sprintf(`{"id":3,"sku":%q,"descricao":%q,"tipo":"S","situacao":"A","precos":{"preco":10}}`, name+" sku", name+" product")},
		} {
			body := fmt.Appendf(nil, `{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":1}}`, row.data)
			page, err := replica.DecodeContactProductPage(body, 100, 0)
			if err != nil {
				return err
			}
			if _, err := row.resource.StartSweep(ctx, tx, account, revision, false); err != nil {
				return err
			}
			if err := row.resource.StoreReferencePage(ctx, tx, account, page, revision, revision, false); err != nil {
				return err
			}
			if err := row.resource.CompleteSweep(ctx, tx, account, revision, 1, false); err != nil {
				return err
			}
			if err := row.resource.ObserveList(ctx, tx, account, time.Now().UTC()); err != nil {
				return err
			}
			if _, err := replica.StoreReference(ctx, tx, account, row.resource.Name, detailRevision, []byte(row.data), true); err != nil {
				return err
			}
		}
		detail := fmt.Sprintf(`{"id":42,"numeroPedido":%d,"situacao":3,"cliente":{"id":7,"nome":%q},"idNotaFiscal":9,"itens":[{"produto":{"id":3,"tipo":"P"},"quantidade":2},{"produto":{"id":3,"tipo":"P"},"quantidade":3}]}`, number, name+" customer")
		if err := replica.StoreOrderDetail(ctx, tx, account, 42, detailRevision, []byte(detail)); err != nil {
			return err
		}
		if err := replica.StoreOrderDetail(ctx, tx, account, 43, detailRevision, fmt.Appendf(nil, `{"id":43,"numeroPedido":%d,"situacao":1}`, number+1)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,initial_load_done,last_sync,lag,list_observed_at)
 VALUES ($1,$2,true,statement_timestamp(),interval '0',statement_timestamp())`, account, replica.Orders.Name)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func testMCPCoverageScope(t *testing.T, e *env, first, second string) {
	t.Helper()
	ctx := t.Context()
	tx, err := replica.BeginSnapshotRead(ctx, e.pool, []string{e.ids[first]})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var permitted, denied bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.read_coverage($1, $3)),
 EXISTS (SELECT FROM replica.read_coverage($2, $3))`, e.ids[first], e.ids[second], replica.Orders.Name).Scan(&permitted, &denied)
	if err != nil || !permitted || denied {
		t.Fatalf("coverage scope permitted=%v denied=%v: %v", permitted, denied, err)
	}
}

func sendMCP(t *testing.T, g *instance, token, method, name, arguments string) response {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	params := `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},` +
		`"io.modelcontextprotocol/clientCapabilities":{}}`
	if name != "" {
		params += fmt.Sprintf(`,"name":%q,"arguments":%s`, name, arguments)
	}
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":%q,"params":{%s}}`, method, params)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, g.api+"/mcp", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "api.example.test"
	request.Header.Set("Origin", mcpTestOrigin)
	request.Header.Set("CF-Connecting-IP", "192.0.2.10")
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Mcp-Protocol-Version", "2026-07-28")
	request.Header.Set("Mcp-Method", method)
	if name != "" {
		request.Header.Set("Mcp-Name", name)
	}
	res, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 145<<10))
	if err != nil {
		t.Fatal(err)
	}
	return response{status: res.StatusCode, header: res.Header, body: string(data)}
}

func parseMCP(t *testing.T, res response) mcpResponse {
	t.Helper()
	var envelope struct {
		Result *mcpResponse
	}
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &envelope) != nil || envelope.Result == nil {
		t.Fatalf("MCP response %d: %s", res.status, res.body)
	}
	return *envelope.Result
}
