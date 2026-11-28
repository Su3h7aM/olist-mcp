package mcp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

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
	handler, err := transport(service, "https://api.example.test")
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
		{"oversize", "POST", "", "", strings.Repeat(" ", maxRequestBytes+1), 413},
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
