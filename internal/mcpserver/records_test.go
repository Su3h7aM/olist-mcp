package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

func replicaVerifier(grant ...string) func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
	return func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: "owner", Expiration: time.Now().Add(time.Minute), Scopes: []string{"olist:read"}, Extra: map[string]any{"accounts": grant}}, nil
	}
}

func serveReplica(t *testing.T, reader ReplicaReader) *mcp.ClientSession {
	t.Helper()
	wrapped, _, err := ProtectedReplica("https://example.com", replicaVerifier("a"), reader)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer example")
		wrapped.ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: httpServer.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

func TestListRecordsEnforcesGrant(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a", "b")
	seedReplicaCatalog(t, database, "a")
	seedReplicaCatalog(t, database, "b")
	reader := openReplicaReader(t, database)
	wrapped, _, err := ProtectedReplica("https://example.com", replicaVerifier("a"), reader)
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Authorization", "Bearer example")
		wrapped.ServeHTTP(w, r)
	}))
	defer httpServer.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: httpServer.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	// A client may omit limit and offset; the schema must not require them.
	omitted, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_records", Arguments: map[string]any{"account": "a", "resource": "produtos"}})
	if err != nil || omitted.IsError {
		t.Fatalf("list without limit and offset: %v, %+v", err, omitted)
	}
	if omitted.StructuredContent == nil {
		t.Fatal("no structured content for the default page")
	}
	// An explicit bad value is still refused, not silently replaced.
	for _, limit := range []int{-1, 101} {
		bad, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_records", Arguments: map[string]any{"account": "a", "resource": "produtos", "limit": limit}})
		if err != nil || !bad.IsError {
			t.Fatalf("limit %d accepted: %v", limit, err)
		}
	}
	for _, tc := range []struct {
		account string
		denied  bool
	}{{"a", false}, {"b", true}} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_records", Arguments: map[string]any{"account": tc.account, "resource": "produtos", "limit": 10, "offset": 0}})
		if err != nil {
			t.Fatal(err)
		}
		if res.IsError != tc.denied {
			t.Fatalf("account %s denied %v", tc.account, res.IsError)
		}
	}
}

func listPage(t *testing.T, session *mcp.ClientSession, args map[string]any) map[string]any {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_records", Arguments: args})
	if err != nil || res.IsError {
		t.Fatalf("list %v: %v %+v", args, err, res)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestListRecordsPaginationAndView(t *testing.T) {
	database := openReplicaDB(t, "a")
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	for _, id := range []string{"1", "2", "3"} {
		product := json.RawMessage(`{"id": ` + id + `, "sku": "S` + id + `", "descricao": "D` + id + `", "tipo": "S", "situacao": "A", "unidade": "un", "gtin": "G", "precos": {"preco": 7.5}}`)
		if _, err := replicaingest.WriteProductList(ctx, database, "a", product, now); err != nil {
			t.Fatal(err)
		}
	}
	reader := openReplicaReader(t, database)
	session := serveReplica(t, reader)
	// The public name maps to the replica rows.
	first := listPage(t, session, map[string]any{"account": "a", "resource": "produtos", "limit": 2})
	if first["resource"] != "produtos" || first["view"] != "summary" {
		t.Fatalf("envelope: %v", first)
	}
	if _, present := first["total"]; present {
		t.Fatalf("replica total must be omitted when unknown: %v", first)
	}
	items := first["items"].([]any)
	if len(items) != 2 || first["has_more"] != true || first["next_offset"] != float64(2) || first["limit"] != float64(2) || first["offset"] != float64(0) {
		t.Fatalf("first page: %v", first)
	}
	payload := items[0].(map[string]any)["payload"].(map[string]any)
	for _, k := range []string{"id", "sku", "descricao", "gtin", "situacao", "unidade", "precos"} {
		if _, present := payload[k]; !present {
			t.Fatalf("summary misses %q: %v", k, payload)
		}
	}
	if _, present := payload["account_id"]; present {
		t.Fatalf("summary leaks account scope: %v", payload)
	}
	second := listPage(t, session, map[string]any{"account": "a", "resource": "produtos", "limit": 2, "offset": 2})
	if len(second["items"].([]any)) != 1 || second["has_more"] != false {
		t.Fatalf("second page: %v", second)
	}
	if _, present := second["next_offset"]; present {
		t.Fatalf("last page must omit next_offset: %v", second)
	}
	full := listPage(t, session, map[string]any{"account": "a", "resource": "produtos", "view": "full", "limit": 1})
	fullPayload := full["items"].([]any)[0].(map[string]any)["payload"].(map[string]any)
	if full["view"] != "full" {
		t.Fatalf("view: %v", full)
	}
	if _, present := fullPayload["sku"]; !present {
		t.Fatalf("full view misses stored columns: %v", fullPayload)
	}
	if _, present := fullPayload["account_id"]; present {
		t.Fatalf("full view leaks account scope: %v", fullPayload)
	}
	if len(fullPayload) <= len(payload) {
		t.Fatalf("full view must carry more than the summary: %v", fullPayload)
	}
}

func TestListRecordsIsolatesAccounts(t *testing.T) {
	database := openReplicaDB(t, "a", "b")
	seedReplicaCatalog(t, database, "a")
	seedReplicaCatalog(t, database, "b")
	ctx := context.Background()
	now := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
	renamed := json.RawMessage(`{"id": 100, "sku": "SKU-OTHER", "descricao": "Other", "tipo": "S", "situacao": "A"}`)
	if _, err := replicaingest.WriteProductList(ctx, database, "b", renamed, now); err != nil {
		t.Fatal(err)
	}
	reader := openReplicaReader(t, database)
	session := serveReplica(t, reader)
	got := listPage(t, session, map[string]any{"account": "a", "resource": "produtos", "limit": 10})
	items := got["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items: %v", got)
	}
	payload := items[0].(map[string]any)["payload"].(map[string]any)
	if payload["sku"] != "SKU-1" {
		t.Fatalf("account a leaks account b rows: %v", payload)
	}
}
