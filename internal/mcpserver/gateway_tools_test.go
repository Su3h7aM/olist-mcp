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
	"github.com/su3h7am/olist-mcp/internal/store"
)

type fakeGateway struct {
	recordRes   RecordResult
	recordErr   error
	gotRefresh  bool
	gotAccount  string
	searchRes   SearchResult
	searchErr   error
	gotQuery    SearchQuery
	gotSearchAc string
	searchCalls int
	recordCalls int
}

func (f *fakeGateway) Record(_ context.Context, account, resource, id string, refresh bool) (RecordResult, error) {
	f.recordCalls++
	f.gotAccount = account
	f.gotRefresh = refresh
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
	db := newFakeReadStore()
	seedRecord(db, "a", "produtos", "1", `{"id":1}`)
	req := requestWithAccounts([]string{"a"})
	// Nil gateway keeps mirror behaviour with source mirror.
	_, out, err := getRecord(db)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "1"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Source != "mirror" {
		t.Fatalf("mirror source = %q", out.Source)
	}
	// Gateway path reports olist source.
	gw := &fakeGateway{recordRes: gwRecordResult()}
	_, gout, err := getRecordWithGateway(db, gw)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "9"})
	if err != nil {
		t.Fatal(err)
	}
	if gout.Source != "olist" || gout.ID != "9" {
		t.Fatalf("gateway record = %+v", gout)
	}
	// Refresh passes through to the Gateway.
	gw2 := &fakeGateway{recordRes: gwRecordResult()}
	if _, _, err := getRecordWithGateway(db, gw2)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "9", Refresh: true}); err != nil {
		t.Fatal(err)
	}
	if !gw2.gotRefresh {
		t.Fatal("refresh not passed to the Gateway")
	}
}

func TestGetRecordGatewayErrors(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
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
		_, _, err := getRecordWithGateway(db, gw)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "1"})
		if err == nil || err.Error() != tc.want {
			t.Fatalf("%s: got %v want %q", tc.name, err, tc.want)
		}
	}
	// Unknown error text must not leak.
	gw := &fakeGateway{recordErr: errors.New("super secret internals")}
	_, _, err := getRecordWithGateway(db, gw)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "1"})
	if err == nil || strings.Contains(err.Error(), "super secret") {
		t.Fatalf("leaked internals: %v", err)
	}
	// Grant and validation run before any Gateway call.
	gw = &fakeGateway{recordRes: gwRecordResult()}
	bad := requestWithAccounts([]string{"a"})
	if _, _, err := getRecordWithGateway(db, gw)(ctx, bad, getRecordInput{Account: "b", Resource: "produtos", ID: "1"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("grant: %v", err)
	}
	if _, _, err := getRecordWithGateway(db, gw)(ctx, bad, getRecordInput{Account: "a", Resource: "nope", ID: "1"}); err == nil {
		t.Fatal("expected resource error")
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
	if _, _, err := h(ctx, req, searchRecordsInput{Account: "b", Resource: "produtos"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("grant: %v", err)
	}
	for _, tc := range []struct {
		name string
		in   searchRecordsInput
	}{
		{"bad resource", searchRecordsInput{Account: "a", Resource: "notas"}},
		{"limit too big", searchRecordsInput{Account: "a", Resource: "produtos", Limit: MaxSearchLimit + 1}},
		{"negative offset", searchRecordsInput{Account: "a", Resource: "produtos", Offset: -1}},
		{"bad date_from", searchRecordsInput{Account: "a", Resource: "pedidos", DateFrom: "2026/01/02"}},
		{"bad date_to", searchRecordsInput{Account: "a", Resource: "pedidos", DateTo: "Jan 2"}},
		{"bad updated_since", searchRecordsInput{Account: "a", Resource: "produtos", UpdatedSince: "2026-01-02"}},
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
	_, out, err := h(ctx, req, searchRecordsInput{Account: "a", Resource: "produtos"})
	if err != nil {
		t.Fatal(err)
	}
	// Why defaults matter: omitting limit/details must still bound the live query.
	if gw.gotQuery.Limit != 10 || !gw.gotQuery.Details {
		t.Fatalf("defaults: %+v", gw.gotQuery)
	}
	if out.Source != "olist" || out.Total != 1 || out.Offset != 0 || len(out.Items) != 1 || out.Items[0].ID != "1" {
		t.Fatalf("output: %+v", out)
	}
	// Filters and newest_first pass through.
	f := false
	gw2 := &fakeGateway{searchRes: SearchResult{}}
	h2 := searchHandler(gw2)
	in := searchRecordsInput{Account: "a", Resource: "pedidos", Name: "ada", Code: "C1", TaxID: "123", Email: "a@b.c", Number: 7, Status: "1", DateFrom: "2026-01-01", DateTo: "2026-02-01", UpdatedSince: "2026-01-01 10:00:00", NewestFirst: true, Limit: 5, Offset: 2, Details: &f}
	if _, _, err := h2(ctx, req, in); err != nil {
		t.Fatal(err)
	}
	q := gw2.gotQuery
	if q.Filters.Name != "ada" || q.Filters.Code != "C1" || q.Filters.TaxID != "123" || q.Filters.Email != "a@b.c" || q.Filters.Number != 7 || q.Filters.Status != "1" || q.Filters.DateFrom != "2026-01-01" || q.Filters.DateTo != "2026-02-01" || q.Filters.UpdatedSince != "2026-01-01 10:00:00" || !q.NewestFirst || q.Limit != 5 || q.Offset != 2 || q.Details {
		t.Fatalf("passthrough: %+v", q)
	}
}

func toolNames(t *testing.T, db *fakeReadStore, gw Gateway) []string {
	t.Helper()
	ctx := context.Background()
	verifier := func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: "owner", Expiration: time.Now().Add(time.Minute), Scopes: []string{"olist:read"}, Extra: map[string]any{"accounts": []string{"a"}}}, nil
	}
	var wrapped http.Handler
	var err error
	if gw == nil {
		wrapped, _, err = ProtectedMirror("https://example.com", verifier, db)
	} else {
		wrapped, _, err = ProtectedGateway("https://example.com", verifier, db, gw)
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

func TestSearchToolAbsentWithoutGateway(t *testing.T) {
	db := newFakeReadStore()
	if slices.Contains(toolNames(t, db, nil), "search_records") {
		t.Fatal("search_records present without a Gateway")
	}
	if !slices.Contains(toolNames(t, db, &fakeGateway{}), "search_records") {
		t.Fatal("search_records missing with a Gateway")
	}
}

func TestSearchRecordsErrorMapping(t *testing.T) {
	ctx := context.Background()
	req := requestWithAccounts([]string{"a"})
	gw := &fakeGateway{searchErr: ErrNotConnected}
	if _, _, err := searchHandler(gw)(ctx, req, searchRecordsInput{Account: "a", Resource: "produtos"}); err == nil || err.Error() != ErrNotConnected.Error() {
		t.Fatalf("not connected: %v", err)
	}
	gw2 := &fakeGateway{searchErr: errors.New("secret backend")}
	if _, _, err := searchHandler(gw2)(ctx, req, searchRecordsInput{Account: "a", Resource: "produtos"}); err == nil || err.Error() != "could not read the record" || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unknown: %v", err)
	}
}

func TestSearchRecordsNotePassthrough(t *testing.T) {
	ctx := context.Background()
	req := requestWithAccounts([]string{"a"})
	// Empty note stays empty.
	gw := &fakeGateway{searchRes: SearchResult{Total: 0}}
	_, out, err := searchHandler(gw)(ctx, req, searchRecordsInput{Account: "a", Resource: "produtos"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Note != "" {
		t.Fatalf("note: %q", out.Note)
	}
	// A short-page explanation reaches the agent.
	gw2 := &fakeGateway{searchRes: SearchResult{Total: 5, Note: "rate limit stopped the search after 2 matches"}}
	_, out2, err := searchHandler(gw2)(ctx, req, searchRecordsInput{Account: "a", Resource: "pedidos"})
	if err != nil {
		t.Fatal(err)
	}
	if out2.Note != "rate limit stopped the search after 2 matches" {
		t.Fatalf("note: %q", out2.Note)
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
	when := time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC)
	db := newFakeReadStore()
	db.coverage["a\x00produtos"] = store.Coverage{AccountID: "a", Resource: "produtos", SyncClass: "full", Status: store.StatusComplete, LastSuccessAt: when}
	info := coverageInfo(ctx, db, "a", "produtos")
	if info.Status != "complete" || !info.Complete || info.LastSuccessAt == "" {
		t.Fatalf("complete: %+v", info)
	}
	db.coverage["a\x00produtos"] = store.Coverage{AccountID: "a", Resource: "produtos", SyncClass: "full", Status: store.StatusPartial, LastSuccessAt: when}
	info = coverageInfo(ctx, db, "a", "produtos")
	if info.Status != "partial" || info.Complete {
		t.Fatalf("partial: %+v", info)
	}
	info = coverageInfo(ctx, db, "a", "contatos")
	if info.Status != "pending" || info.Complete {
		t.Fatalf("missing: %+v", info)
	}
}

func callList(t *testing.T, db *fakeReadStore) map[string]any {
	t.Helper()
	ctx := context.Background()
	verifier := func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: "owner", Expiration: time.Now().Add(time.Minute), Scopes: []string{"olist:read"}, Extra: map[string]any{"accounts": []string{"a"}}}, nil
	}
	wrapped, _, err := ProtectedGateway("https://example.com", verifier, db, &fakeGateway{})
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
	newSeeded := func() *fakeReadStore {
		db := newFakeReadStore()
		seedRecord(db, "a", "produtos", "1", `{"id":1}`)
		return db
	}
	db := newSeeded()
	db.coverage["a\x00produtos"] = store.Coverage{AccountID: "a", Resource: "produtos", SyncClass: "full", Status: store.StatusComplete, LastSuccessAt: time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC)}
	got := callList(t, db)
	if got["source"] != "mirror" {
		t.Fatalf("source: %v", got)
	}
	cov := got["coverage"].(map[string]any)
	if cov["status"] != "complete" || cov["complete"] != true {
		t.Fatalf("coverage: %v", cov)
	}
	if note, _ := got["note"].(string); note != "" {
		t.Fatalf("complete must not warn: %q", note)
	}
	db = newSeeded()
	db.coverage["a\x00produtos"] = store.Coverage{AccountID: "a", Resource: "produtos", SyncClass: "full", Status: store.StatusPartial}
	got = callList(t, db)
	cov = got["coverage"].(map[string]any)
	if cov["complete"] != false {
		t.Fatalf("partial: %v", cov)
	}
	note, _ := got["note"].(string)
	if !strings.Contains(note, "search_records") {
		t.Fatalf("partial note: %q", note)
	}
	db = newSeeded()
	got = callList(t, db)
	cov = got["coverage"].(map[string]any)
	if cov["status"] != "pending" || cov["complete"] != false {
		t.Fatalf("pending: %v", cov)
	}
	if note, _ := got["note"].(string); !strings.Contains(note, "search_records") {
		t.Fatalf("pending note: %q", note)
	}
}
