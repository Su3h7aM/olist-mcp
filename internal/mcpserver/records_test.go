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
	"github.com/su3h7am/olist-mcp/internal/replicaread"
)

type shapeReader struct{}

func (shapeReader) Page(_ context.Context, _, _ string, limit, offset int) (replicaread.Page, error) {
	return replicaread.Page{Items: []json.RawMessage{json.RawMessage(`{"id":9007199254740993,"nested":{"label":"kept"}}`)}, Total: 3, Limit: limit, Offset: offset}, nil
}

func (shapeReader) Record(context.Context, string, string, string) (json.RawMessage, bool, error) {
	return json.RawMessage(`{"id":9007199254740993,"nested":{"label":"kept"}}`), true, nil
}

func (shapeReader) Coverage(context.Context, string, string) (replicaread.Coverage, error) {
	return replicaread.Coverage{Status: "done", Complete: true}, nil
}

func TestRecordShapesAndPagination(t *testing.T) {
	ctx := context.Background()
	req := requestWithAccounts([]string{"a"})
	_, list, err := listRecords(shapeReader{})(ctx, req, ListInput{Resource: "produtos", Limit: 1, Offset: 1})
	if err != nil || list.Total != 3 || !list.HasMore || list.NextOffset == nil || *list.NextOffset != 2 {
		t.Fatalf("list=%+v err=%v", list, err)
	}
	_, record, err := getRecord(shapeReader{})(ctx, req, getRecordInput{Resource: "produtos", ID: "9007199254740993"})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []any{list.Items[0], record.Payload} {
		object := item.(map[string]any)
		if object["id"] != json.Number("9007199254740993") || object["nested"].(map[string]any)["label"] != "kept" {
			t.Fatalf("shape changed: %#v", object)
		}
	}
}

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
	payload := items[0].(map[string]any)
	if payload["sku"] != "SKU-1" {
		t.Fatalf("account a leaks account b rows: %v", payload)
	}
}
