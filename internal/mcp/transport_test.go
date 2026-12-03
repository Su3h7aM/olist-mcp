package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

func TestJSONTransport(t *testing.T) {
	service := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "0"}, &sdk.ServerOptions{HasTools: true})
	service.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			credential, ok := proxy.CredentialFromContext(ctx)
			if !ok || credential.ID != "test-credential" {
				t.Error("SDK lost the authenticated request context")
			}
			return next(ctx, method, req)
		}
	})
	handler, err := transport(service, nil, "https://api.example.test")
	if err != nil {
		t.Fatal(err)
	}
	listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(proxy.WithCredential(r.Context(), &policy.Credential{ID: "test-credential"})))
	}))
	defer listener.Close()
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	for _, tc := range []struct {
		name, method, host, origin, body string
		status                           int
	}{
		{"local", "POST", "", "", list, 200},
		{"tunnel", "POST", "api.example.test", "https://api.example.test", list, 200},
		{"host", "POST", "fake.example.test", "", list, 403},
		{"origin", "POST", "api.example.test", "https://fake.example.test", list, 403},
		{"get", "GET", "", "", "", 405},
		{"oversize", "POST", "", "", list + strings.Repeat(" ", maxRequestBytes), 413},
		{"whitespace", "POST", "", "", list + " \n", 200},
		{"trailing text", "POST", "", "", list + "garbage", 400},
		{"trailing object", "POST", "", "", list + list, 400},
		{"batch", "POST", "", "", "[" + list + "]", 400},
		{"subscribe", "POST", "", "", strings.Replace(list, "tools/list", "subscriptions/listen", 1), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request, err := http.NewRequestWithContext(t.Context(), tc.method, listener.URL, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			request.Host = tc.host
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Accept", "application/json, text/event-stream")
			if tc.origin != "" {
				request.Header.Set("Origin", tc.origin)
			}
			response, err := listener.Client().Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			body, _ := io.ReadAll(response.Body)
			if response.StatusCode != tc.status {
				t.Fatalf("status %d, want %d, body %s", response.StatusCode, tc.status, body)
			}
			if tc.status == 200 && (!strings.Contains(string(body), `"tools":[]`) || response.Header.Get("Mcp-Session-Id") != "") {
				t.Fatalf("expected one sessionless tool list, got %s", body)
			}
		})
	}
}

func TestStatelessCapabilities(t *testing.T) {
	handler, err := New(TypedRead{}, nil, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ method, version, params string }{
		{"initialize", "2025-11-25", `{"protocolVersion":"2025-11-25","clientInfo":{"name":"test","version":"0"},"capabilities":{}}`},
		{"server/discover", "2026-07-28", `{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"test","version":"0"},"io.modelcontextprotocol/clientCapabilities":{}}}`},
	} {
		t.Run(test.method, func(t *testing.T) {
			body := `{"jsonrpc":"2.0","id":1,"method":"` + test.method + `","params":` + test.params + `}`
			request := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Accept", "application/json, text/event-stream")
			request.Header.Set("Mcp-Protocol-Version", test.version)
			request.Header.Set("Mcp-Method", test.method)
			request = request.WithContext(proxy.WithCredential(request.Context(), &policy.Credential{ID: "test-credential"}))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			var message struct {
				Result struct{ Capabilities sdk.ServerCapabilities }
			}
			if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &message) != nil {
				t.Fatalf("response = %d %s", response.Code, response.Body)
			}
			tools := message.Result.Capabilities.Tools
			if tools == nil || tools.ListChanged {
				t.Errorf("tools capability = %+v, want tools without listChanged", tools)
			}
			if cache := response.Header().Get("Cache-Control"); cache != "no-store" {
				t.Errorf("Cache-Control = %q", cache)
			}
		})
	}
}

type discoveryReader struct{ TypedReader }

func (discoveryReader) ReadSchema(*policy.Credential) map[string]any {
	return map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{
		"include": map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": false}},
		"count":   map[string]any{"type": "boolean", "default": false},
	}}
}

func TestToolListUsesObjectSchemas(t *testing.T) {
	grants := make(map[string]policy.ModuleGrant)
	for _, module := range catalog.Modules() {
		if offered := catalog.OfferedLevels(module); len(offered) > 0 {
			grants[module] = policy.ModuleGrant{Level: offered[len(offered)-1]}
		}
	}
	credential := &policy.Credential{ID: "test", Accounts: map[string]map[string]policy.ModuleGrant{"test": grants}}
	handler, err := New(TypedRead{Reader: discoveryReader{}}, nil, struct{ Writer }{}, struct{ DocumentReader }{}, "")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "http://localhost/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request = request.WithContext(proxy.WithCredential(request.Context(), credential))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	var message struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema any
			}
		}
	}
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &message) != nil {
		t.Fatalf("invalid tools/list response (HTTP %d)", response.Code)
	}
	want := map[string]bool{readTool: true, describeTool: true, documentTool: true}
	for _, mutation := range writeTools() {
		want[mutation.spec.name] = true
	}
	for _, tool := range message.Result.Tools {
		if !want[tool.Name] {
			t.Errorf("unexpected tool %s", tool.Name)
		}
		delete(want, tool.Name)
		checkSchemaObjects(t, tool.Name, tool.InputSchema)
		switch tool.Name {
		case readTool:
			props := tool.InputSchema.(map[string]any)["properties"].(map[string]any)
			if props["count"].(map[string]any)["default"] != false {
				t.Error("read schema lost its boolean default")
			}
		case "update_order":
			props := tool.InputSchema.(map[string]any)["properties"].(map[string]any)
			for _, name := range []string{"account", "idempotency_key", "id"} {
				object, ok := props[name].(map[string]any)
				if !ok || len(object) != 0 {
					t.Errorf("%s.%s must be an empty object, got %v", tool.Name, name, props[name])
				}
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("missing tools %v", want)
	}
}

func checkSchemaObjects(t *testing.T, path string, value any) {
	t.Helper()
	object, ok := value.(map[string]any)
	if !ok {
		t.Errorf("%s must be a schema object, got %v", path, value)
		return
	}
	for key, value := range object {
		switch key {
		case "properties", "patternProperties", "dependentSchemas", "$defs", "definitions":
			children, ok := value.(map[string]any)
			if !ok {
				t.Errorf("%s.%s must be an object, got %v", path, key, value)
				continue
			}
			for name, child := range children {
				checkSchemaObjects(t, path+"."+key+"."+name, child)
			}
		case "oneOf", "anyOf", "allOf", "prefixItems":
			children, ok := value.([]any)
			if !ok {
				t.Errorf("%s.%s must be an array, got %v", path, key, value)
				continue
			}
			for index, child := range children {
				checkSchemaObjects(t, fmt.Sprintf("%s.%s[%d]", path, key, index), child)
			}
		case "items", "additionalItems", "unevaluatedItems", "contains", "additionalProperties", "unevaluatedProperties",
			"propertyNames", "not", "if", "then", "else", "contentSchema":
			checkSchemaObjects(t, path+"."+key, value)
		}
	}
}
