package mcpserver

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/su3h7am/olist-mcp/internal/store"
)

type fakeReadStore struct {
	records       map[string]store.Record
	coverage      map[string]store.Coverage
	coverageErr   error
	getErr        error
	getCalls      int
	coverageCalls int
}

func fakeKey(parts ...string) string {
	key := ""
	for i, p := range parts {
		if i > 0 {
			key += "\x00"
		}
		key += p
	}
	return key
}

func newFakeReadStore() *fakeReadStore {
	return &fakeReadStore{records: map[string]store.Record{}, coverage: map[string]store.Coverage{}}
}

func (f *fakeReadStore) List(_ context.Context, account, resource string, _, _ int) ([]store.Record, error) {
	var out []store.Record
	for _, r := range f.records {
		if r.AccountID == account && r.Resource == resource {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeReadStore) Get(_ context.Context, account, resource, id string) (store.Record, error) {
	f.getCalls++
	if f.getErr != nil {
		return store.Record{}, f.getErr
	}
	r, ok := f.records[fakeKey(account, resource, id)]
	if !ok {
		return store.Record{}, sql.ErrNoRows
	}
	return r, nil
}

func (f *fakeReadStore) GetCoverage(_ context.Context, account, resource string) (store.Coverage, error) {
	f.coverageCalls++
	if f.coverageErr != nil {
		return store.Coverage{}, f.coverageErr
	}
	c, ok := f.coverage[fakeKey(account, resource)]
	if !ok {
		return store.Coverage{}, store.ErrNoCoverage
	}
	return c, nil
}

func requestWithAccounts(accounts []string) *mcp.CallToolRequest {
	if accounts == nil {
		return &mcp.CallToolRequest{}
	}
	return &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: &auth.TokenInfo{Extra: map[string]any{"accounts": accounts}}}}
}

func seedRecord(f *fakeReadStore, account, resource, id, payload string) {
	f.records[fakeKey(account, resource, id)] = store.Record{AccountID: account, Resource: resource, RemoteID: id, Payload: json.RawMessage(payload), ObservedAt: time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)}
}

func TestAddAccountToolsRegisters(t *testing.T) {
	if err := addAccountTools(New(), newFakeReadStore()); err != nil {
		t.Fatalf("addAccountTools: %v", err)
	}
	if err := addAccountTools(nil, newFakeReadStore()); err == nil {
		t.Fatal("expected error for nil server")
	}
}

func TestAccountToolsRejectNilTokenInfo(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	seedRecord(db, "a", "produtos", "1", `{"id":1}`)
	if _, _, err := getRecord(db)(ctx, requestWithAccounts(nil), getRecordInput{Account: "a", Resource: "produtos", ID: "1"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("get_record nil TokenInfo: %v", err)
	}
	if _, _, err := syncStatus(db)(ctx, requestWithAccounts(nil), syncStatusInput{Account: "a"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("sync_status nil TokenInfo: %v", err)
	}
	bare := &mcp.CallToolRequest{Extra: &mcp.RequestExtra{}}
	if _, _, err := getRecord(db)(ctx, bare, getRecordInput{Account: "a", Resource: "produtos", ID: "1"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("get_record nil TokenInfo struct: %v", err)
	}
	if _, _, err := syncStatus(db)(ctx, bare, syncStatusInput{Account: "a"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("sync_status nil TokenInfo struct: %v", err)
	}
}

func TestAccountToolsRejectOutsideGrant(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	seedRecord(db, "a", "produtos", "1", `{"id":1}`)
	req := requestWithAccounts([]string{"a"})
	if _, _, err := getRecord(db)(ctx, req, getRecordInput{Account: "b", Resource: "produtos", ID: "1"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("get_record outside grant: %v", err)
	}
	if _, _, err := syncStatus(db)(ctx, req, syncStatusInput{Account: "b"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("sync_status outside grant: %v", err)
	}
	for _, wide := range []string{"all", "*"} {
		if _, _, err := getRecord(db)(ctx, req, getRecordInput{Account: wide, Resource: "produtos", ID: "1"}); err == nil || err.Error() != "account access denied" {
			t.Fatalf("get_record %q must not widen access: %v", wide, err)
		}
		if _, _, err := syncStatus(db)(ctx, req, syncStatusInput{Account: wide}); err == nil || err.Error() != "account access denied" {
			t.Fatalf("sync_status %q must not widen access: %v", wide, err)
		}
	}
}

func TestGetRecordRejectsUngrantedExisting(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	seedRecord(db, "b", "produtos", "9", `{"id":9}`)
	req := requestWithAccounts([]string{"a"})
	if _, _, err := getRecord(db)(ctx, req, getRecordInput{Account: "b", Resource: "produtos", ID: "9"}); err == nil || err.Error() != "account access denied" {
		t.Fatalf("ungranted existing record: %v", err)
	}
}

func TestGetRecordPreservesLargeNumbers(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	seedRecord(db, "a", "pedidos", "7", `{"id":123456789012345678}`)
	req := requestWithAccounts([]string{"a"})
	_, out, err := getRecord(db)(ctx, req, getRecordInput{Account: "a", Resource: "pedidos", ID: "7"})
	if err != nil {
		t.Fatal(err)
	}
	m, ok := out.Payload.(map[string]any)
	if !ok {
		t.Fatalf("payload type %T", out.Payload)
	}
	n, ok := m["id"].(json.Number)
	if !ok {
		t.Fatalf("id type %T", m["id"])
	}
	if n.String() != "123456789012345678" {
		t.Fatalf("precision lost: %s", n.String())
	}
	if out.ID != "7" || out.Account != "a" || out.Resource != "pedidos" || out.ObservedAt == "" {
		t.Fatalf("envelope: %+v", out)
	}
}

func TestGetRecordNotFound(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	req := requestWithAccounts([]string{"a"})
	if _, _, err := getRecord(db)(ctx, req, getRecordInput{Account: "a", Resource: "produtos", ID: "missing"}); err == nil || err.Error() != "record not found" {
		t.Fatalf("expected record not found, got %v", err)
	}
}

func TestGetRecordRejectsBadResourceAndEmptyID(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	seedRecord(db, "a", "produtos", "1", `{"id":1}`)
	req := requestWithAccounts([]string{"a"})
	for _, tc := range []struct {
		name  string
		input getRecordInput
	}{
		{"unsupported resource", getRecordInput{Account: "a", Resource: "notas", ID: "1"}},
		{"empty resource", getRecordInput{Account: "a", Resource: "", ID: "1"}},
		{"empty id", getRecordInput{Account: "a", Resource: "produtos", ID: ""}},
	} {
		if _, out, err := getRecord(db)(ctx, req, tc.input); err == nil {
			t.Fatalf("%s: expected error", tc.name)
		} else if out != (RecordOutput{}) {
			t.Fatalf("%s: expected empty output on error, got %+v", tc.name, out)
		}
	}
	if _, _, err := getRecord(db)(ctx, req, getRecordInput{Account: "a", Resource: "notas", ID: "1"}); err == nil || err.Error() != "unsupported resource" {
		t.Fatalf("unsupported resource message: %v", err)
	}
}

func TestSyncStatusPendingAndValues(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	when := time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC)
	db.coverage[fakeKey("a", "produtos")] = store.Coverage{AccountID: "a", Resource: "produtos", SyncClass: "full", Status: store.StatusComplete, LastSuccessAt: when, Cursor: "cur-1"}
	req := requestWithAccounts([]string{"a"})
	_, out, err := syncStatus(db)(ctx, req, syncStatusInput{Account: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Account != "a" || len(out.Resources) != 3 {
		t.Fatalf("envelope: %+v", out)
	}
	wantOrder := []string{"produtos", "contatos", "pedidos"}
	for i, want := range wantOrder {
		if out.Resources[i].Resource != want {
			t.Fatalf("order: got %+v", out.Resources)
		}
	}
	got := out.Resources[0]
	if got.Status != "complete" || got.SyncClass != "full" || got.Cursor != "cur-1" || got.LastSuccessAt != when.UTC().Format(time.RFC3339Nano) {
		t.Fatalf("produtos: %+v", got)
	}
	for _, r := range out.Resources[1:] {
		if r.Status != "pending" || r.LastSuccessAt != "" || r.Cursor != "" || r.SyncClass != "" {
			t.Fatalf("missing coverage must be pending and empty: %+v", r)
		}
	}
}

func TestSyncStatusCoverageFailure(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	db.coverageErr = errors.New("boom")
	req := requestWithAccounts([]string{"a"})
	if _, out, err := syncStatus(db)(ctx, req, syncStatusInput{Account: "a"}); err == nil || err.Error() != "coverage query failed" {
		t.Fatalf("expected coverage query failed, got %v", err)
	} else if len(out.Resources) != 0 {
		t.Fatalf("expected empty output on error, got %+v", out)
	}
}

func TestGetRecordSuccess(t *testing.T) {
	ctx := context.Background()
	db := newFakeReadStore()
	seedRecord(db, "a", "contatos", "42", `{"name":"ada"}`)
	req := requestWithAccounts([]string{"a"})
	_, out, err := getRecord(db)(ctx, req, getRecordInput{Account: "a", Resource: "contatos", ID: "42"})
	if err != nil {
		t.Fatal(err)
	}
	if out.Account != "a" || out.Resource != "contatos" || out.ID != "42" {
		t.Fatalf("envelope: %+v", out)
	}
	m, ok := out.Payload.(map[string]any)
	if !ok || m["name"] != "ada" {
		t.Fatalf("payload: %v", out.Payload)
	}
	if _, err := time.Parse(time.RFC3339Nano, out.ObservedAt); err != nil {
		t.Fatalf("observed_at: %v", err)
	}
}
