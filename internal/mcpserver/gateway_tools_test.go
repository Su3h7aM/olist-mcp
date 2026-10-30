package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type fakeGateway struct {
	recordRes   RecordResult
	recordErr   error
	gotAccount  string
	gotResource string
	searchRes   SearchResult
	searchErr   error
	gotQuery    SearchQuery
	gotSearchAc string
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

func (f *fakeGateway) Search(_ context.Context, account string, q SearchQuery) (SearchResult, error) {
	f.searchCalls++
	f.gotSearchAc = account
	f.gotQuery = q
	if f.searchErr != nil {
		return SearchResult{}, f.searchErr
	}
	return f.searchRes, nil
}

func gwRecordResult() RecordResult {
	return RecordResult{ID: "9", Payload: json.RawMessage(`{"id":9}`), ObservedAt: time.Date(2026, 10, 2, 3, 4, 5, 0, time.UTC), Source: SourceOlist}
}

func TestGetRecordGatewaySources(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	reader := openReplicaReader(t, database)
	req := requestWithAccounts([]string{"a"})
	// Nil gateway keeps replica behaviour with source replica.
	_, out, err := getRecord(reader)(ctx, req, getRecordInput{Account: "a", Resource: "products", ID: "100"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Source != "replica" {
		t.Fatalf("replica source = %q", out.Source)
	}
	// Gateway path reports olist source.
	gw := &fakeGateway{recordRes: gwRecordResult()}
	_, gout, err := getRecordWithGateway(reader, gw)(ctx, req, getRecordInput{Account: "a", Resource: "products", ID: "9"})
	if err != nil {
		t.Fatal(err)
	}
	if gout.Source != "olist" || gout.ID != "9" {
		t.Fatalf("gateway record = %+v", gout)
	}
	// The public name maps to the stored name before the backend call.
	if gw.gotResource != "produtos" || gout.Resource != "products" {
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
		_, _, err := getRecordWithGateway(reader, gw)(ctx, req, getRecordInput{Account: "a", Resource: "products", ID: "100"})
		if err == nil || err.Error() != tc.want {
			t.Fatalf("%s: got %v want %q", tc.name, err, tc.want)
		}
	}
	// Unknown error text must not leak.
	gw := &fakeGateway{recordErr: errors.New("super secret internals")}
	_, _, err := getRecordWithGateway(reader, gw)(ctx, req, getRecordInput{Account: "a", Resource: "products", ID: "100"})
	if err == nil || strings.Contains(err.Error(), "super secret") {
		t.Fatalf("leaked internals: %v", err)
	}
	// Grant and validation run before any Gateway call.
	gw = &fakeGateway{recordRes: gwRecordResult()}
	bad := requestWithAccounts([]string{"a"})
	if _, _, err := getRecordWithGateway(reader, gw)(ctx, bad, getRecordInput{Account: "b", Resource: "products", ID: "100"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("grant: %v", err)
	}
	if _, _, err := getRecordWithGateway(reader, gw)(ctx, bad, getRecordInput{Account: "a", Resource: "nope", ID: "100"}); err == nil {
		t.Fatal("expected resource error")
	}
	if _, _, err := getRecordWithGateway(reader, gw)(ctx, bad, getRecordInput{Account: "a", Resource: "products", ID: ""}); err == nil || err.Error() != "id is required" {
		t.Fatalf("empty id: %v", err)
	}
	if gw.recordCalls != 0 {
		t.Fatalf("gateway called %d times before validation", gw.recordCalls)
	}
}

func searchHandler(gw Gateway) func(context.Context, *mcp.CallToolRequest, searchRecordsInput) (*mcp.CallToolResult, searchRecordsOutput, error) {
	return searchRecords(gw)
}

func TestSearchRecordsValidation(t *testing.T) {
	ctx := context.Background()
	gw := &fakeGateway{searchRes: SearchResult{Items: nil, Total: 0}}
	h := searchHandler(gw)
	req := requestWithAccounts([]string{"a"})
	// Grant denied for account b.
	if _, _, err := h(ctx, req, searchRecordsInput{Account: "b", Resource: "products"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("grant: %v", err)
	}
	for _, tc := range []struct {
		name string
		in   searchRecordsInput
	}{
		{"bad resource", searchRecordsInput{Account: "a", Resource: "notas"}},
		{"stored name rejected", searchRecordsInput{Account: "a", Resource: "produtos"}},
		{"limit too big", searchRecordsInput{Account: "a", Resource: "products", Limit: MaxSearchLimit + 1}},
		{"negative limit", searchRecordsInput{Account: "a", Resource: "products", Limit: -1}},
		{"negative offset", searchRecordsInput{Account: "a", Resource: "products", Offset: -1}},
		{"bad status for resource", searchRecordsInput{Account: "a", Resource: "products", Status: "B"}},
		{"bad date_from", searchRecordsInput{Account: "a", Resource: "orders", DateFrom: "2026/01/02"}},
		{"bad date_to", searchRecordsInput{Account: "a", Resource: "orders", DateTo: "Jan 2"}},
		{"bad updated_since", searchRecordsInput{Account: "a", Resource: "products", UpdatedSince: "2026-01-02"}},
		{"bad view", searchRecordsInput{Account: "a", Resource: "products", View: "tiny"}},
	} {
		if _, _, err := h(ctx, req, tc.in); err == nil {
			t.Fatalf("%s accepted", tc.name)
		}
	}
}

func TestSearchRecordsDefaultsAndPassthrough(t *testing.T) {
	ctx := context.Background()
	gw := &fakeGateway{searchRes: SearchResult{Items: []RecordResult{{ID: "1", Payload: json.RawMessage(`{"id":1}`), ObservedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Source: SourceOlist}}, Total: 1}}
	h := searchHandler(gw)
	req := requestWithAccounts([]string{"a"})
	_, out, err := h(ctx, req, searchRecordsInput{Account: "a", Resource: "products"})
	if err != nil {
		t.Fatal(err)
	}
	// Why defaults matter: omitting limit/details must still bound the live query.
	if gw.gotQuery.Limit != 10 || !gw.gotQuery.Details {
		t.Fatalf("defaults: %+v", gw.gotQuery)
	}
	if gw.gotQuery.Resource != "produtos" {
		t.Fatalf("resource not mapped: %+v", gw.gotQuery)
	}
	if out.Source != "olist" || out.Resource != "products" || out.View != "summary" || out.Total != 1 || out.Offset != 0 || out.Limit != 10 || len(out.Items) != 1 || out.Items[0].ID != "1" {
		t.Fatalf("output: %+v", out)
	}
	if out.HasMore || out.NextOffset != nil {
		t.Fatalf("last page must not page on: %+v", out)
	}
	// Filters and newest_first pass through.
	f := false
	gw2 := &fakeGateway{searchRes: SearchResult{}}
	h2 := searchHandler(gw2)
	in := searchRecordsInput{Account: "a", Resource: "orders", Name: "ada", Code: "C1", TaxID: "123", Email: "a@b.c", Number: 7, Status: "1", DateFrom: "2026-01-01", DateTo: "2026-02-01", UpdatedSince: "2026-01-01 10:00:00", NewestFirst: true, Limit: 5, Offset: 2, Details: &f}
	if _, _, err := h2(ctx, req, in); err != nil {
		t.Fatal(err)
	}
	q := gw2.gotQuery
	if q.Resource != "pedidos" || q.Filters.Name != "ada" || q.Filters.Code != "C1" || q.Filters.TaxID != "123" || q.Filters.Email != "a@b.c" || q.Filters.Number != 7 || q.Filters.Status != "1" || q.Filters.DateFrom != "2026-01-01" || q.Filters.DateTo != "2026-02-01" || q.Filters.UpdatedSince != "2026-01-01 10:00:00" || !q.NewestFirst || q.Limit != 5 || q.Offset != 2 || q.Details {
		t.Fatalf("passthrough: %+v", q)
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

func TestSearchToolAbsentWithoutGateway(t *testing.T) {
	reader := seededGatewayReader(t)
	if slices.Contains(toolNames(t, reader, nil), "search_records") {
		t.Fatal("search_records present without a Gateway")
	}
	if !slices.Contains(toolNames(t, reader, &fakeGateway{}), "search_records") {
		t.Fatal("search_records missing with a Gateway")
	}
}

func TestSearchRecordsErrorMapping(t *testing.T) {
	ctx := context.Background()
	req := requestWithAccounts([]string{"a"})
	gw := &fakeGateway{searchErr: ErrNotConnected}
	if _, _, err := searchHandler(gw)(ctx, req, searchRecordsInput{Account: "a", Resource: "products"}); err == nil || err.Error() != ErrNotConnected.Error() {
		t.Fatalf("not connected: %v", err)
	}
	gw2 := &fakeGateway{searchErr: errors.New("secret backend")}
	if _, _, err := searchHandler(gw2)(ctx, req, searchRecordsInput{Account: "a", Resource: "products"}); err == nil || err.Error() != "could not read the record" || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unknown: %v", err)
	}
}

func TestSearchRecordsNotePassthrough(t *testing.T) {
	ctx := context.Background()
	req := requestWithAccounts([]string{"a"})
	// Empty note stays empty.
	gw := &fakeGateway{searchRes: SearchResult{Total: 0}}
	_, out, err := searchHandler(gw)(ctx, req, searchRecordsInput{Account: "a", Resource: "products"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Note != "" {
		t.Fatalf("note: %q", out.Note)
	}
	// A short-page explanation reaches the agent.
	gw2 := &fakeGateway{searchRes: SearchResult{Total: 5, Note: "rate limit stopped the search after 2 matches"}}
	_, out2, err := searchHandler(gw2)(ctx, req, searchRecordsInput{Account: "a", Resource: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	if out2.Note != "rate limit stopped the search after 2 matches" {
		t.Fatalf("note: %q", out2.Note)
	}
}

func TestSearchRecordsHasMoreAndView(t *testing.T) {
	ctx := context.Background()
	req := requestWithAccounts([]string{"a"})
	mkItem := func(id string) RecordResult {
		return RecordResult{ID: id, Payload: json.RawMessage(`{"id":` + id + `,"sku":"S","descricao":"D","situacao":"A"}`), ObservedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Source: SourceOlist}
	}
	// A full page of a larger set pages on.
	gw := &fakeGateway{searchRes: SearchResult{Items: []RecordResult{mkItem("1"), mkItem("2")}, Total: 5, Offset: 0}}
	_, out, err := searchHandler(gw)(ctx, req, searchRecordsInput{Account: "a", Resource: "products", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !out.HasMore || out.NextOffset == nil || *out.NextOffset != 2 {
		t.Fatalf("has_more: %+v", out)
	}
	// Summary view projects the small field set.
	m, ok := out.Items[0].Payload.(map[string]any)
	if !ok {
		t.Fatalf("payload type %T", out.Items[0].Payload)
	}
	for _, k := range []string{"id", "sku", "descricao", "situacao"} {
		if _, present := m[k]; !present {
			t.Fatalf("summary misses %q: %v", k, m)
		}
	}
	// Full view keeps the whole payload.
	gw2 := &fakeGateway{searchRes: SearchResult{Items: []RecordResult{mkItem("1")}, Total: 1, Offset: 0}}
	_, full, err := searchHandler(gw2)(ctx, req, searchRecordsInput{Account: "a", Resource: "products", View: "full"})
	if err != nil {
		t.Fatal(err)
	}
	if full.View != "full" {
		t.Fatalf("view: %+v", full)
	}
	if full.HasMore || full.NextOffset != nil {
		t.Fatalf("single match must not page on: %+v", full)
	}
}

func TestSearchDescriptionDocumentsStatuses(t *testing.T) {
	for _, want := range []string{"10 Em Devolucao", "A (active)", "NOT produtos", "order creation date"} {
		if !strings.Contains(searchRecordsDescription, want) {
			t.Fatalf("description missing %q", want)
		}
	}
}

func TestListRecordsCoverageFields(t *testing.T) {
	ctx := context.Background()
	database := openReplicaDB(t, "a")
	seedReplicaCatalog(t, database, "a")
	markReplicaDone(t, database, "a", "products")
	reader := openReplicaReader(t, database)
	info := coverageInfo(ctx, reader, "a", "products")
	if info.Status != "done" || !info.Complete || info.LastSuccessAt == "" {
		t.Fatalf("done: %+v", info)
	}
	if _, err := database.ExecContext(ctx,
		`INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done) VALUES('a', 'contacts', 1, 'running', 1)`); err != nil {
		t.Fatal(err)
	}
	info = coverageInfo(ctx, reader, "a", "customers")
	if info.Status != "running" || info.Complete {
		t.Fatalf("running: %+v", info)
	}
	info = coverageInfo(ctx, reader, "a", "orders")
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
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_records", Arguments: map[string]any{"account": "a", "resource": "products"}})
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
	if !strings.Contains(note, "search_records") {
		t.Fatalf("running note: %q", note)
	}
	got = callList(t, newSeeded(t))
	cov = got["coverage"].(map[string]any)
	if cov["status"] != "pending" || cov["complete"] != false {
		t.Fatalf("pending: %v", cov)
	}
	if note, _ := got["note"].(string); !strings.Contains(note, "search_records") {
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
		if tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint {
			t.Fatalf("%s must not be open-world: %+v", tool.Name, tool.Annotations)
		}
	}
	liveTools := listServerTools(t, seededGatewayReader(t), &fakeGateway{})
	byName := map[string]*mcp.Tool{}
	for _, tool := range liveTools {
		byName[tool.Name] = tool
	}
	for _, want := range []string{"search_records", "get_record"} {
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
	_, _, err := getRecordWithGateway(reader, gw)(context.Background(), requestWithAccounts([]string{"a"}), getRecordInput{Account: "b", Resource: "invoices", ID: "77"})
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
	_, out, err := getRecordWithGateway(reader, gw)(context.Background(), requestWithAccounts([]string{"a"}), getRecordInput{Resource: "invoices", ID: "9"})
	if err != nil || out.ReplicaSaved == nil || *out.ReplicaSaved || out.ReplicaSaveError != "write_failed" {
		t.Fatalf("out=%+v err=%v", out, err)
	}
}
