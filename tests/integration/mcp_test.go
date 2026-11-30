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
	grants := []storage.ModuleGrant{filteredGrant("", replica.ListOrders, map[string][]string{"situacao": {"3"}})}
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first}, grants); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	before := e.olist.callCount()
	if got := g.send(request{method: http.MethodPost, url: g.api + "/mcp/"}); got.status != http.StatusNotFound {
		t.Fatalf("MCP path suffix got HTTP %d", got.status)
	}
	testMCPCoverageScope(t, e, first, second)
	for _, token := range []string{partner.Token, e.serviceToken} {
		res := sendMCP(t, g, token, "tools/list", "", `{}`)
		tools := parseMCP(t, res).Tools
		t.Logf("tools/list (%s): %d bytes", map[bool]string{true: "full", false: "orders"}[token == e.serviceToken], len(res.body))
		want := 2
		if token == e.serviceToken {
			want++
		}
		if len(tools) != want || tools[0].Name != "describe" || tools[1].Name != "read" || !tools[0].Annotations.ReadOnlyHint || !tools[1].Annotations.ReadOnlyHint || res.header.Get("Mcp-Session-Id") != "" {
			t.Fatalf("tool list = %s", res.body)
		}
	}
	old := sendMCP(t, g, partner.Token, "tools/call", "search_orders", `{}`)
	unknown := sendMCP(t, g, partner.Token, "tools/call", "unknown_tool", `{}`)
	if !parseMCP(t, old).IsError || old.body != unknown.body {
		t.Fatal("removed and unknown tools have different responses")
	}
	const wideID int64 = 9007199254740993
	if err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
		revision, err := replica.ReserveOrderRevision(t.Context(), tx)
		if err != nil {
			return err
		}
		return replica.StoreOrderDetail(t.Context(), tx, e.ids[first], wideID, revision, fmt.Appendf(nil, `{"id":%d,"numeroPedido":11}`, wideID))
	}); err != nil {
		t.Fatal(err)
	}
	wide := readMCP(t, g, e.serviceToken, fmt.Sprintf(`{"entity":"orders","accounts":[%q],"id":%d,"fields":["id"]}`, first, wideID))
	if wide.Error != nil || len(wide.Rows) != 1 || !strings.Contains(string(wide.Rows[0].Data), fmt.Sprintf(`%d`, wideID)) {
		t.Fatalf("order ID did not survive JSON decoding: %+v", wide)
	}
	filtered := sendMCP(t, g, partner.Token, "tools/call", "read", `{"entity":"orders","fields":["id"]}`)
	if parseMCP(t, filtered).IsError {
		t.Fatalf("filtered read = %s", filtered.body)
	}
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first}, nil); err != nil {
		t.Fatal(err)
	}
	if tools := parseMCP(t, sendMCP(t, g, partner.Token, "tools/list", "", `{}`)).Tools; len(tools) != 0 {
		t.Fatalf("no-grant tool list = %+v", tools)
	}
	if err := e.creds.Revoke(t.Context(), actor, partner.Credential.ID); err != nil {
		t.Fatal(err)
	}
	e.assertError(sendMCP(t, g, partner.Token, "tools/list", "", `{}`), http.StatusUnauthorized, "unauthorized")
	if got := e.olist.callCount(); got != before {
		t.Fatalf("warm reads made %d upstream calls", got-before)
	}
	g.stop()
	rows, err := e.store.ListAccessLogs(t.Context(), storage.AccessLogFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.RequestID != filtered.header.Get("X-Request-Id") {
			continue
		}
		if row.Path != "/mcp" || row.CredentialID == nil || *row.CredentialID != partner.Credential.ID ||
			row.OperationID != replica.ListOrders || row.AccountSlug != first || row.ClientIP != "192.0.2.10" ||
			row.Attempts != 0 || !reflect.DeepEqual(row.FixedFilters["situacao"], []string{"3"}) || row.QueryString != "" {
			t.Fatal("MCP access log has wrong scope or filters")
		}
		return
	}
	t.Fatal("MCP call is missing from the access log")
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
			if err := row.resource.ObserveList(ctx, tx, account, time.Now().UTC(), nil); err != nil {
				return err
			}
			if _, err := replica.StoreRecord(ctx, tx, account, row.resource.Name, detailRevision, []byte(row.data), true); err != nil {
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
		_, err := tx.Exec(ctx, `UPDATE replica_coverage SET initial_load_done=true,last_sync=statement_timestamp(),lag=interval '0',list_observed_at=statement_timestamp()
 WHERE account_id=$1 AND resource=$2`, account, replica.Orders.Name)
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
	// Discovery carries every registered entity, so each parity group grows it.
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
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
