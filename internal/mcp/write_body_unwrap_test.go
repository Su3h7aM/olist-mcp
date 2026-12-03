package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func writeFixture(t *testing.T, name string) writeTool {
	t.Helper()
	for _, tool := range writeTools() {
		if tool.spec.name == name {
			return tool
		}
	}
	t.Fatal("missing write tool", name)
	return writeTool{}
}

func bodyArgument(body string, escaped bool) json.RawMessage {
	if escaped {
		encoded, _ := json.Marshal(body)
		body = string(encoded)
	}
	return json.RawMessage(`{"account":"test","idempotency_key":"test-key","body":` + body + `}`)
}

func TestWriteBodyUnwrap(t *testing.T) {
	mutation := writeFixture(t, "create_order")
	native, err := mutation.request(bodyArgument(`{ "a":1, "b":2 }`, false), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body string
		same bool
	}{{`{"a":1,"b":2}`, true}, {`{"b":2,"a":1}`, false}, {`{"a":1.0,"b":2}`, false}} {
		got, err := mutation.request(bodyArgument(tc.body, true), nil)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(native.Body, got.Body) != tc.same {
			t.Errorf("body %s: %s", tc.body, got.Body)
		}
	}
	if _, err := mutation.request(bodyArgument(`{`, true), nil); err == nil {
		t.Fatal("invalid JSON accepted")
	}
	multipart := writeTool{op: catalog.Operation{WriteMedia: multipartMedia}}
	fields := map[string]bool{"xml": true, "number": false}
	first, err := multipart.request(bodyArgument(`{"xml":"PHgvPg==","number":1}`, false), fields)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		body string
		same bool
	}{{`{"number":1,"xml":"PHgvPg=="}`, true}, {`{"number":2,"xml":"PHgvPg=="}`, false}, {`{"number":1,"xml":"eQ=="}`, false}} {
		got, err := multipart.request(bodyArgument(tc.body, true), fields)
		if err != nil {
			t.Fatal(err)
		}
		if (bytes.Equal(first.Body, got.Body) && first.ContentType == got.ContentType) != tc.same {
			t.Errorf("multipart %s", tc.body)
		}
	}
}

type captureWrite struct{ inputs []proxy.ToolWrite }

func (c *captureWrite) WriteTool(_ context.Context, _ *policy.Credential, input proxy.ToolWrite) (*olist.Response, proxy.Report, string) {
	c.inputs = append(c.inputs, input)
	return &olist.Response{Status: http.StatusOK}, proxy.Report{Status: http.StatusOK}, ""
}

func TestWriteBodyTransport(t *testing.T) {
	mutation := writeFixture(t, "create_order")
	writer := &captureWrite{}
	service := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	registry := &tools{writer: writer, byName: make(map[string]tool)}
	registerWriteTools(registry, service)
	handler, err := transport(service, registry.byName, "")
	if err != nil {
		t.Fatal(err)
	}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[string]policy.ModuleGrant{"test": {mutation.op.Scope().Module: {Level: mutation.op.Scope().Capability}}}}
	call := func(name, body string) int {
		t.Helper()
		payload := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + name + `","arguments":` + body + `}}`
		req := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req = req.WithContext(proxy.WithCredential(req.Context(), credential))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	near := `{"note":"` + strings.Repeat("a", writes.MaxBodyBytes-20) + `"}`
	for _, escaped := range []bool{false, true} {
		if status := call("create_order", string(bodyArgument(near, escaped))); status != http.StatusOK {
			t.Fatalf("near limit escaped=%t status=%d", escaped, status)
		}
	}
	if len(writer.inputs) != 2 || !bytes.Equal(writer.inputs[0].Body, writer.inputs[1].Body) {
		t.Fatal("near-limit inputs did not reach writer equally")
	}
	exact := `{"note":"` + strings.Repeat("a", writes.MaxBodyBytes-len(`{"note":""}`)) + `"}`
	for _, escaped := range []bool{false, true} {
		if status := call("create_order", string(bodyArgument(exact, escaped))); status != http.StatusOK {
			t.Fatalf("exact limit escaped=%t status=%d", escaped, status)
		}
	}
	if len(writer.inputs) != 4 || len(writer.inputs[2].Body) != writes.MaxBodyBytes || !bytes.Equal(writer.inputs[2].Body, writer.inputs[3].Body) {
		t.Fatal("exact-limit inputs did not reach writer equally")
	}
	tooLarge := `{"note":"` + strings.Repeat("a", writes.MaxBodyBytes) + `"}`
	if status := call("create_order", string(bodyArgument(tooLarge, true))); status != http.StatusOK || len(writer.inputs) != 4 {
		t.Fatalf("decoded limit status=%d writes=%d", status, len(writer.inputs))
	}
	if status := call("create_order", string(bodyArgument(tooLarge, false))); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("native limit status=%d", status)
	}
	if status := call("create_order", string(bodyArgument(strings.Repeat("\\", maxEscapedBodyBytes/2+1), true))); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("escaped limit status=%d", status)
	}
	if status := call("unknown", `{"value":"`+strings.Repeat("a", maxRequestBytes)+`"}`); status != http.StatusRequestEntityTooLarge {
		t.Fatalf("non-write status=%d", status)
	}
	for _, invalid := range []string{`{"invalid":`, `[]`} {
		if status := call("create_order", string(bodyArgument(invalid, true))); status != http.StatusOK || len(writer.inputs) != 4 {
			t.Fatalf("invalid body %q: status=%d writes=%d", invalid, status, len(writer.inputs))
		}
	}
}
