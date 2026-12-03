//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestGatewayMCPWrites(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	first, second := companies[0], companies[1]
	token := e.writer([]string{first, second},
		writeGrant(http.MethodPost, "/pedidos", first), writeGrant(http.MethodPost, "/pedidos", second),
		writeGrant(http.MethodPost, "/orcamentos", first), writeGrant(http.MethodDelete, "/orcamentos/1", first),
	)
	g := e.start()
	g.authorize(first, second)
	if readOnly := parseMCP(t, sendMCP(t, g, e.serviceToken, "tools/list", "", `{}`)); len(readOnly.Tools) != 3 || readOnly.Tools[0].Name != "describe" || readOnly.Tools[1].Name != "read" {
		t.Fatalf("read credential received %d tools, want read, read_document and describe", len(readOnly.Tools))
	}
	var listing struct {
		Result struct {
			Tools []struct {
				Name        string
				Annotations map[string]bool
			}
		}
	}
	listed := sendMCP(t, g, token, "tools/list", "", `{}`)
	if listed.status != http.StatusOK || json.Unmarshal([]byte(listed.body), &listing) != nil {
		t.Fatalf("unexpected write tool list: %s", listed.body)
	}
	wantTools := []string{
		"add_order_markers", "add_quote_markers", "convert_quote_to_order", "create_order", "create_order_invoice",
		"create_order_production", "create_quote", "delete_quote", "delete_quote_markers", "describe", "post_order_accounts",
		"post_order_stock", "read", "replace_order_items", "reverse_order_accounts", "reverse_order_stock", "set_order_status",
		"set_quote_status", "update_order", "update_order_markers", "update_order_tracking", "update_quote",
	}
	var names []string
	for _, tool := range listing.Result.Tools {
		names = append(names, tool.Name)
	}
	if !slices.Equal(names, wantTools) {
		t.Fatalf("write tools = %v, want %v", names, wantTools)
	}
	for _, tool := range listing.Result.Tools {
		// Insert/edit includes read, so the write credential reads too.
		if tool.Name == "describe" || tool.Name == "read" {
			if !tool.Annotations["readOnlyHint"] {
				t.Fatalf("%s lacks the read-only annotation", tool.Name)
			}
			continue
		}
		if _, present := tool.Annotations["readOnlyHint"]; present || !tool.Annotations["idempotentHint"] {
			t.Errorf("%s annotations = %v", tool.Name, tool.Annotations)
		}
		if strings.HasPrefix(tool.Name, "delete_") && !tool.Annotations["destructiveHint"] {
			t.Errorf("%s lacks the destructive annotation", tool.Name)
		}
	}
	call := func(name, args string) response { return sendMCP(t, g, token, "tools/call", name, args) }
	const key = "order-write-fixture"
	const payload = `{"observacoes":"fictional-mcp-order"}`
	args := func(account, key, body string) string {
		return fmt.Sprintf(`{"account":%q,"idempotency_key":%q,"body":%s}`, account, key, body)
	}
	for _, refused := range []response{
		sendMCP(t, g, e.serviceToken, "tools/call", "create_order", args(first, key, payload)),
		call("create_quote", args(second, key, `{}`)),
		call("create_order", fmt.Sprintf(`{"account":%q,"body":{}}`, first)),
		call("create_order", args(first, "invalid key", payload)),
	} {
		if !parseMCP(t, refused).IsError {
			t.Fatalf("refused call succeeded: %s", refused.body)
		}
	}
	if e.olist.callCount() != 0 {
		t.Fatal("refused write reached Olist")
	}
	created := call("create_order", args(first, key, payload))
	order := checkMCPWrite(t, created, first, http.StatusOK, "")
	if order.ID <= 0 || order.OrderNumber == "" {
		t.Fatalf("missing order ID or number: %s", created.body)
	}
	if replay := call("create_order", args(first, key, `{ "observacoes" : "fictional-mcp-order" }`)); replay.body != created.body {
		t.Fatalf("MCP replay differs: %s", replay.body)
	}
	checkMCPWrite(t, call("create_order", args(first, key, `{}`)), first, http.StatusConflict, "idempotency_conflict")
	other := checkMCPWrite(t, call("create_order", args(second, key, payload)), second, http.StatusOK, "")
	if other.ID != order.ID || other.OrderNumber == order.OrderNumber {
		t.Fatal("the fake accounts did not create separate orders with the same ID")
	}
	mirror := decodeOrderCreation(t, g.send(g.writeRequest(token, first, http.MethodPost, "/pedidos", key, payload)))
	if mirror.ID != order.ID || mirror.Number != order.OrderNumber || len(e.olist.writesOf(first)) != 1 || len(e.olist.writesOf(second)) != 1 {
		t.Fatal("MCP and mirror did not share the same write record")
	}
	updated := call("set_order_status", fmt.Sprintf(`{"account":%q,"idempotency_key":"status-fixture","id":%d,"body":{"situacao":6}}`, first, order.ID))
	checkMCPWrite(t, updated, first, http.StatusNoContent, "")
	var orderStatus int
	if err := e.pool.QueryRow(t.Context(), `SELECT (detail->>'situacao')::int FROM replica.orders WHERE account_id=$1 AND olist_id=$2 AND revision=write_revision`, e.ids[first], order.ID).Scan(&orderStatus); err != nil || orderStatus != 6 {
		t.Fatalf("updated replica status = %d, %v", orderStatus, err)
	}
	quote := checkMCPWrite(t, call("create_quote", args(first, "quote-fixture", `{"observacao":"fictional"}`)), first, http.StatusOK, "")
	if quote.ID <= 0 || quote.QuoteNumber == "" {
		t.Fatal("missing quote ID or number")
	}
	deleteArgs := fmt.Sprintf(`{"account":%q,"idempotency_key":"delete-fixture","id":%d}`, first, quote.ID)
	deleted := call("delete_quote", deleteArgs)
	checkMCPWrite(t, deleted, first, http.StatusNoContent, "")
	if replay := call("delete_quote", deleteArgs); replay.body != deleted.body {
		t.Fatalf("delete replay differs: %s", replay.body)
	}
	const wideID = 9007199254740993
	checkMCPWrite(t, call("delete_quote", fmt.Sprintf(`{"account":%q,"idempotency_key":"wide-id-fixture","id":%d}`, first, int64(wideID))), first, http.StatusNotFound, "")
	upstream := e.olist.writesOf(first)
	if len(upstream) != 5 || upstream[4].path != fmt.Sprintf("/orcamentos/%d", int64(wideID)) {
		t.Fatal("unexpected upstream write count or changed 64-bit ID")
	}
	for _, item := range upstream {
		if item.header.Get("Idempotency-Key") != "" || item.query != "" {
			t.Fatal("Gateway metadata escaped to Olist")
		}
	}
	g.stop()
	rows, err := e.store.ListAccessLogs(t.Context(), storage.AccessLogFilter{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.RequestID == created.header.Get("X-Request-Id") {
			if row.Path != "/mcp" || row.AccountSlug != first || row.OperationID != "CriarPedidoAction" || row.Attempts != 2 || row.CredentialID == nil || row.QueryString != "" {
				t.Fatalf("invalid access log entry: %+v", row)
			}
			var entries int
			if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM write_log WHERE account_id=$1 AND operation_id=$2 AND credential_id=$3 AND upstream_status=200`, e.ids[first], row.OperationID, *row.CredentialID).Scan(&entries); err != nil || entries != 1 {
				t.Fatalf("write log entries for the MCP create = %d, %v", entries, err)
			}
			logged, err := json.Marshal(rows)
			if err != nil {
				t.Fatal(err)
			}
			e.assertNoSecretsIn("the access log", string(logged), key, "fictional-mcp-order")
			e.assertNoSecretsIn("the log", e.logs.String(), key, "fictional-mcp-order")
			return
		}
	}
	t.Fatal("MCP create is missing from the access log")
}

func TestGatewayMCPWriteUncertainAcrossRestart(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin, "GATEWAY_UPSTREAM_TIMEOUT": "500ms"})
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/pedidos", account))
	g := e.start()
	g.authorize(account)
	e.olist.script(account, fault{hang: true})
	args := fmt.Sprintf(`{"account":%q,"idempotency_key":"uncertain-mcp-fixture","body":{}}`, account)
	checkMCPWrite(t, sendMCP(t, g, token, "tools/call", "create_order", args), account, http.StatusConflict, "write_uncertain")
	await(t, e.olist.ended)
	g.stop()
	restarted := e.start()
	checkMCPWrite(t, sendMCP(t, restarted, token, "tools/call", "create_order", args), account, http.StatusConflict, "write_uncertain")
	if got := len(e.olist.writesOf(account)); got != 1 {
		t.Fatalf("uncertain write reached Olist %d times", got)
	}
}

func TestGatewayMCPWriteBodyLimit(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/orcamentos", account))
	g := e.start()
	g.authorize(account)
	const prefix, suffix = `{"observacao":"`, `"}`
	const limit = 2 << 20
	for _, size := range []int{limit, limit + 1} {
		body := prefix + strings.Repeat("x", size-len(prefix)-len(suffix)) + suffix
		args := fmt.Sprintf(`{"account":%q,"idempotency_key":"limit-%d","body":%s}`, account, size, body)
		res := sendMCP(t, g, token, "tools/call", "create_quote", args)
		if size == limit {
			checkMCPWrite(t, res, account, http.StatusOK, "")
		} else if res.status != http.StatusRequestEntityTooLarge {
			t.Fatalf("oversize write = %d %s, want 413", res.status, res.body)
		}
	}
	if got := len(e.olist.writesOf(account)); got != 1 {
		t.Fatalf("upstream writes = %d, want one", got)
	}
}

type mcpCreatedRecord struct {
	ID          int64
	OrderNumber string `json:"numeroPedido"`
	QuoteNumber string `json:"numeroProposta"`
}

func checkMCPWrite(t *testing.T, res response, account string, status int, code string) mcpCreatedRecord {
	t.Helper()
	var envelope struct {
		Result struct {
			IsError bool
			Data    struct {
				Account, Code, Message string
				Status                 int
				Body                   json.RawMessage
			} `json:"structuredContent"`
		}
	}
	data := &envelope.Result.Data
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &envelope) != nil || data.Account != account || data.Status != status || data.Code != code || envelope.Result.IsError != (status >= 400) {
		t.Fatalf("write result = %d %s, want account=%s status=%d code=%s", res.status, res.body, account, status, code)
	}
	if code == "write_uncertain" && !strings.Contains(data.Message, "uncertain") {
		t.Fatalf("uncertain response lacks guidance: %s", res.body)
	}
	var record mcpCreatedRecord
	if status == http.StatusOK && json.Unmarshal(data.Body, &record) != nil {
		t.Fatalf("invalid write body: %s", data.Body)
	}
	return record
}
