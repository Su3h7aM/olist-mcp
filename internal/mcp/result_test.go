package mcp

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/query"
)

func TestBoundedResultPreservesScope(t *testing.T) {
	data, err := json.Marshal(map[string]string{"value": strings.Repeat("x", maxResultBytes/2)})
	if err != nil {
		t.Fatal(err)
	}
	filters := map[string][]string{"situacao": {"approved"}}
	response := boundedResult(toolResult{Complete: new(true), Accounts: []accountResult{{
		Account: "test-account", Filters: filters, Rows: []json.RawMessage{data}, Complete: new(true),
	}}})
	if !response.IsError {
		t.Fatal("oversized structured and text result was accepted")
	}
	var result toolResult
	if err := json.Unmarshal(response.StructuredContent.(json.RawMessage), &result); err != nil {
		t.Fatal(err)
	}
	if result.Complete != nil || len(result.Accounts) != 1 || result.Accounts[0].Account != "test-account" ||
		result.Accounts[0].Complete != nil || !result.Accounts[0].Truncated || len(result.Accounts[0].Rows) != 0 ||
		!reflect.DeepEqual(result.Accounts[0].Filters, filters) {
		t.Fatalf("bounded response lost scope or contains rows: %+v", result)
	}
}

func TestOrderDetailLabels(t *testing.T) {
	spec := tool{resource: query.AgentOrders, detail: true}
	rows := spec.present([]json.RawMessage{json.RawMessage(`{"id":9007199254740993,"situacao":99,"itens":[{"produto":{"tipo":"P"}}]}`)})
	const expected = `{"id":9007199254740993,"itens":[{"produto":{"tipo":"product"}}],"situacao":"unknown (99)"}`
	if got := string(rows[0]); got != expected {
		t.Fatalf("order detail = %s, want %s", got, expected)
	}
}
