package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
)

type fakeGateway struct {
	recordRes   RecordResult
	recordErr   error
	gotAccount  string
	gotResource string
	searchCalls int
	recordCalls int
}

func (f *fakeGateway) Record(_ context.Context, account, resource, id string) (RecordResult, error) {
	f.recordCalls++
	f.gotAccount = account
	f.gotResource = resource
	if f.recordErr != nil {
		return RecordResult{}, f.recordErr
	}
	return f.recordRes, nil
}

func gwRecordResult() RecordResult {
	return RecordResult{ID: "9", Payload: json.RawMessage(`{"id":9}`), ObservedAt: time.Date(2026, 10, 2, 3, 4, 5, 0, time.UTC), Source: SourceOlist}
}

type expansionReader struct {
	ReplicaReader
	pageExpand, recordExpand bool
}

func (r *expansionReader) Page(ctx context.Context, account, resource string, expand bool, limit, offset int) (replicaread.Page, error) {
	r.pageExpand = expand
	return r.ReplicaReader.Page(ctx, account, resource, expand, limit, offset)
}

func (r *expansionReader) Record(ctx context.Context, account, resource, id string, expand bool) (replicaread.Row, bool, error) {
	r.recordExpand = expand
	return r.ReplicaReader.Record(ctx, account, resource, id, expand)
}

func TestReadToolsPassExpandAndUseReplicaFirst(t *testing.T) {
	db := openReplicaDB(t, "a")
	seedReplicaCatalog(t, db, "a")
	r := &expansionReader{ReplicaReader: openReplicaReader(t, db)}
	req := requestWithAccounts([]string{"a"})
	ctx := context.Background()
	if _, _, err := listRecords(r)(ctx, req, ListInput{Resource: "produtos", Expand: true}); err != nil || !r.pageExpand {
		t.Fatalf("list expand: %v, %v", r.pageExpand, err)
	}
	gw := &fakeGateway{recordRes: gwRecordResult()}
	_, out, err := getRecordWithGateway(r, gw)(ctx, req, getRecordInput{Resource: "produtos", ID: "100", Expand: true})
	if err != nil || !r.recordExpand || gw.recordCalls != 0 || out.Source != "replica" {
		t.Fatalf("record expand=%v calls=%d output=%+v err=%v", r.recordExpand, gw.recordCalls, out, err)
	}
}

func TestGetRecordGatewaySources(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	// Nil gateway keeps replica behaviour with source replica.
	_, out, err := getRecord(reader)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "100"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Source != "replica" {
		t.Fatalf("replica source = %q", out.Source)
	}
	// Gateway path reports olist source.
	gw := &fakeGateway{recordRes: gwRecordResult()}
	_, gout, err := getRecordWithGateway(reader, gw)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "9"})
	if err != nil {
		t.Fatal(err)
	}
	if gout.Source != "olist" || gout.ID != "9" {
		t.Fatalf("gateway record = %+v", gout)
	}
	// The public name maps to the stored name before the backend call.
	if gw.gotResource != "produtos" || gout.Resource != "produtos" {
		t.Fatalf("mapping: backend %q output %q", gw.gotResource, gout.Resource)
	}
}

func TestGetRecordGatewayErrors(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"not found", ErrNotFound, "record not found"},
		{"not connected", ErrNotConnected, ErrNotConnected.Error()},
		{"rate limited", &RateLimitedError{RetryAfter: 30 * time.Second}, (&RateLimitedError{RetryAfter: 30 * time.Second}).Error()},
		{"unknown", errors.New("internal sql secret xyz"), "could not read the record"},
	}
	for _, tc := range cases {
		gw := &fakeGateway{recordErr: tc.err}
		_, _, err := getRecordWithGateway(reader, gw)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "999"})
		if err == nil || err.Error() != tc.want {
			t.Fatalf("%s: got %v want %q", tc.name, err, tc.want)
		}
	}
	// Unknown error text must not leak.
	gw := &fakeGateway{recordErr: errors.New("super secret internals")}
	_, _, err := getRecordWithGateway(reader, gw)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "999"})
	if err == nil || strings.Contains(err.Error(), "super secret") {
		t.Fatalf("leaked internals: %v", err)
	}
	// Grant and validation run before any Gateway call.
	gw = &fakeGateway{recordRes: gwRecordResult()}
	bad := requestWithAccounts([]string{"a"})
	if _, _, err := getRecordWithGateway(reader, gw)(ctx, bad, getRecordInput{Account: "b", Resource: "produtos", ID: "999"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("grant: %v", err)
	}
	if _, _, err := getRecordWithGateway(reader, gw)(ctx, bad, getRecordInput{Account: "a", Resource: "nope", ID: "999"}); err == nil {
		t.Fatal("expected resource error")
	}
	if _, _, err := getRecordWithGateway(reader, gw)(ctx, bad, getRecordInput{Account: "a", Resource: "produtos", ID: ""}); err == nil || err.Error() != "id is required" {
		t.Fatalf("empty id: %v", err)
	}
	if gw.recordCalls != 0 {
		t.Fatalf("gateway called %d times before validation", gw.recordCalls)
	}
}

func toolNames(t *testing.T, reader ReplicaReader, gw Gateway) []string {
	t.Helper()
	ctx := context.Background()
	verifier := func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: "owner", Expiration: time.Now().Add(time.Minute), Scopes: []string{"olist:read"}, Extra: map[string]any{"accounts": []string{"a"}}}, nil
	}
	var wrapped http.Handler
	var err error
	if gw == nil {
		wrapped, _, err = ProtectedReplica("https://example.com", verifier, reader)
	} else {
		wrapped, _, err = ProtectedGateway("https://example.com", verifier, reader, gw)
	}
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
	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func seededGatewayReader(t *testing.T) ReplicaReader {
	t.Helper()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	return openReplicaReader(t, database)
}

func TestListRecordsCoverageFields(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	markReplicaDone(t, database, "a", "products")
	reader := openReplicaReader(t, database)
	info := coverageInfo(ctx, reader, "a", "produtos")
	if info.Status != "done" || !info.Complete || info.LastSuccessAt == "" {
		t.Fatalf("done: %+v", info)
	}
	if _, err := database.ExecContext(ctx,
		`INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done) VALUES('a', 'contacts', 1, 'running', 1)`); err != nil {
		t.Fatal(err)
	}
	info = coverageInfo(ctx, reader, "a", "contatos")
	if info.Status != "running" || info.Complete {
		t.Fatalf("running: %+v", info)
	}
	info = coverageInfo(ctx, reader, "a", "pedidos")
	if info.Status != "pending" || info.Complete {
		t.Fatalf("missing: %+v", info)
	}
}

func callList(t *testing.T, reader ReplicaReader) map[string]any {
	t.Helper()
	ctx := context.Background()
	verifier := func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: "owner", Expiration: time.Now().Add(time.Minute), Scopes: []string{"olist:read"}, Extra: map[string]any{"accounts": []string{"a"}}}, nil
	}
	wrapped, _, err := ProtectedGateway("https://example.com", verifier, reader, &fakeGateway{})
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
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_records", Arguments: map[string]any{"account": "a", "resource": "produtos"}})
	if err != nil || res.IsError {
		t.Fatalf("list: %v %+v", err, res)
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

func TestListRecordsCoverageEndToEnd(t *testing.T) {
	newSeeded := func(t *testing.T) ReplicaReader {
		t.Helper()
		database := openReplicaDB(t, "a")
		seedReplicaCatalog(t, database, "a")
		return openReplicaReader(t, database)
	}
	ctx := context.Background()
	doneDatabase := openReplicaDB(t, "a")
	seedReplicaCatalog(t, doneDatabase, "a")
	markReplicaDone(t, doneDatabase, "a", "products")
	doneReader := openReplicaReader(t, doneDatabase)
	got := callList(t, doneReader)
	if got["source"] != "replica" {
		t.Fatalf("source: %v", got)
	}
	cov := got["coverage"].(map[string]any)
	if cov["status"] != "done" || cov["complete"] != true {
		t.Fatalf("coverage: %v", cov)
	}
	if note, _ := got["note"].(string); note != "" {
		t.Fatalf("done must not warn: %q", note)
	}
	runningDatabase := openReplicaDB(t, "a")
	seedReplicaCatalog(t, runningDatabase, "a")
	if _, err := runningDatabase.ExecContext(ctx,
		`INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done) VALUES('a', 'products', 1, 'running', 1)`); err != nil {
		t.Fatal(err)
	}
	got = callList(t, openReplicaReader(t, runningDatabase))
	cov = got["coverage"].(map[string]any)
	if cov["complete"] != false {
		t.Fatalf("running: %v", cov)
	}
	note, _ := got["note"].(string)
	if !strings.Contains(note, "partial") {
		t.Fatalf("running note: %q", note)
	}
	got = callList(t, newSeeded(t))
	cov = got["coverage"].(map[string]any)
	if cov["status"] != "pending" || cov["complete"] != false {
		t.Fatalf("pending: %v", cov)
	}
	if note, _ := got["note"].(string); !strings.Contains(note, "partial") {
		t.Fatalf("pending note: %q", note)
	}
}

func listServerTools(t *testing.T, reader ReplicaReader, gw Gateway) []*mcp.Tool {
	t.Helper()
	ctx := context.Background()
	verifier := func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: "owner", Expiration: time.Now().Add(time.Minute), Scopes: []string{"olist:read"}, Extra: map[string]any{"accounts": []string{"a"}}}, nil
	}
	var wrapped http.Handler
	var err error
	if gw == nil {
		wrapped, _, err = ProtectedReplica("https://example.com", verifier, reader)
	} else {
		wrapped, _, err = ProtectedGateway("https://example.com", verifier, reader, gw)
	}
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
	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	return res.Tools
}

func TestToolSurfaceNamesAndAnnotations(t *testing.T) {
	mirrorTools := listServerTools(t, seededGatewayReader(t), nil)
	mirrorNames := map[string]*mcp.Tool{}
	for _, tool := range mirrorTools {
		mirrorNames[tool.Name] = tool
	}
	// Replica-only surface: diagnostics, list, get, sync and accounts.
	for _, want := range []string{"olist_diagnostics", "list_records", "get_record", "sync_status", "list_accounts"} {
		if _, ok := mirrorNames[want]; !ok {
			t.Fatalf("mirror tools miss %q: %+v", want, mirrorTools)
		}
	}
	if _, ok := mirrorNames["search_records"]; ok {
		t.Fatal("search_records present without a Gateway")
	}
	// Every tool is read-only and idempotent; only live readers are open-world.
	for _, tool := range mirrorTools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || !tool.Annotations.IdempotentHint {
			t.Fatalf("%s annotations: %+v", tool.Name, tool.Annotations)
		}
		if tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint != (tool.Name == "list_records") {
			t.Fatalf("%s open-world hint: %+v", tool.Name, tool.Annotations)
		}
	}
	liveTools := listServerTools(t, seededGatewayReader(t), &fakeGateway{})
	byName := map[string]*mcp.Tool{}
	for _, tool := range liveTools {
		byName[tool.Name] = tool
	}
	if _, ok := byName["search_records"]; ok {
		t.Fatal("search_records present with a Gateway")
	}
	for _, want := range []string{"get_record"} {
		tool, ok := byName[want]
		if !ok {
			t.Fatalf("live tools miss %q", want)
		}
		if tool.Annotations == nil || tool.Annotations.OpenWorldHint == nil || !*tool.Annotations.OpenWorldHint {
			t.Fatalf("%s must be open-world: %+v", want, tool.Annotations)
		}
	}
	if _, ok := byName["list_accounts"]; !ok {
		t.Fatal("live tools miss list_accounts")
	}
}
func TestGetRecordUngrantedDoesNotCallGateway(t *testing.T) {
	db := openReplicaDB(t, "a")
	reader := openReplicaReader(t, db)
	gw := &fakeGateway{recordRes: gwRecordResult()}
	_, _, err := getRecordWithGateway(reader, gw)(context.Background(), requestWithAccounts([]string{"a"}), getRecordInput{Account: "b", Resource: "notas", ID: "77"})
	if err == nil || gw.recordCalls != 0 {
		t.Fatalf("err=%v calls=%d", err, gw.recordCalls)
	}
}

func TestGetRecordReportsSaveFailure(t *testing.T) {
	db := openReplicaDB(t, "a")
	reader := openReplicaReader(t, db)
	saved := false
	result := gwRecordResult()
	result.ReplicaSaved = &saved
	result.ReplicaSaveError = "write_failed"
	gw := &fakeGateway{recordRes: result}
	_, out, err := getRecordWithGateway(reader, gw)(context.Background(), requestWithAccounts([]string{"a"}), getRecordInput{Resource: "notas", ID: "9"})
	if err != nil || out.ReplicaSaved == nil || *out.ReplicaSaved || out.ReplicaSaveError != "write_failed" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}
