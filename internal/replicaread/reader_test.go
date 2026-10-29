package replicaread

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replica"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	_ "modernc.org/sqlite"
)

// openReaderDB creates a temp-file SQLite database with the replica schema
// and the two accounts the tests share.
func openReaderDB(test *testing.T) *sql.DB {
	test.Helper()
	ctx := context.Background()
	database, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	test.Cleanup(func() { _ = database.Close() })
	if _, err := database.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		test.Fatal(err)
	}
	if _, err := database.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		test.Fatal(err)
	}
	if err := replica.Apply(ctx, database); err != nil {
		test.Fatal(err)
	}
	if _, err := database.ExecContext(ctx, "INSERT INTO accounts(id) VALUES('acc-a'), ('acc-b')"); err != nil {
		test.Fatal(err)
	}
	return database
}

// mustWrite fails the test when a replicaingest writer reports an error.
func mustWrite(test *testing.T, err error) {
	test.Helper()
	if err != nil {
		test.Fatal(err)
	}
}

// seedCatalog writes one product, one contact and one order for accountID.
// The order references the contact, so the orders summary carries the
// cliente name.
func seedCatalog(test *testing.T, database *sql.DB, accountID string) {
	test.Helper()
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	product := json.RawMessage(`{"id": 100, "sku": "SKU-1", "descricao": "Widget", "tipo": "S", "situacao": "A", "unidade": "un", "gtin": "789", "precos": {"preco": 10}}`)
	mustWrite(test, mustResult(replicaingest.WriteProductList(ctx, database, accountID, product, now)))
	contact := json.RawMessage(`{"id": 800, "nome": "Ada", "cpfCnpj": "11122233344", "email": "ada@example.com", "telefone": "555-0199", "situacao": "B"}`)
	mustWrite(test, mustResult(replicaingest.WriteContactList(ctx, database, accountID, contact, now)))
	order := json.RawMessage(`{"id": 12, "numeroPedido": 7, "situacao": 1, "data": "2024-02-03", "cliente": {"id": 800}, "valorTotalPedido": 12.5}`)
	mustWrite(test, mustResult(replicaingest.WriteOrderDetail(ctx, database, accountID, order, now)))
}

// mustResult discards the ingest result and keeps its error.
func mustResult(_ replicaingest.Result, err error) error {
	return err
}

// openSeededReader returns a reader over a database holding the catalog in
// both accounts, with account-specific names to prove isolation.
func openSeededReader(test *testing.T) (*Reader, *sql.DB) {
	test.Helper()
	database := openReaderDB(test)
	seedCatalog(test, database, "acc-a")
	seedCatalog(test, database, "acc-b")
	ctx := context.Background()
	now := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
	renamed := json.RawMessage(`{"id": 100, "sku": "SKU-OTHER", "descricao": "Other Widget", "tipo": "S", "situacao": "A"}`)
	mustWrite(test, mustResult(replicaingest.WriteProductList(ctx, database, "acc-b", renamed, now)))
	reader, err := New(database)
	if err != nil {
		test.Fatal(err)
	}
	return reader, database
}

// fieldKeys returns the sorted-free key set of fields for exact matching.
func fieldKeys(fields map[string]any) map[string]bool {
	keys := make(map[string]bool, len(fields))
	for key := range fields {
		keys[key] = true
	}
	return keys
}

func TestReaderResources(t *testing.T) {
	reader, _ := openSeededReader(t)
	ctx := context.Background()
	cases := []struct {
		name        string
		resource    string
		remoteID    string
		wantSummary map[string]any
	}{
		{
			name:     "products",
			resource: "products",
			remoteID: "100",
			wantSummary: map[string]any{
				"id": int64(100), "sku": "SKU-1", "descricao": "Widget",
				"gtin": "789", "situacao": "A", "unidade": "un", "price": 10.0,
			},
		},
		{
			name:     "customers",
			resource: "customers",
			remoteID: "800",
			wantSummary: map[string]any{
				"id": int64(800), "nome": "Ada", "cpfCnpj": "11122233344",
				"email": "ada@example.com", "telefone": "555-0199", "situacao": "B",
			},
		},
		{
			name:     "orders",
			resource: "orders",
			remoteID: "12",
			wantSummary: map[string]any{
				"id": int64(12), "numeroPedido": int64(7), "data": "2024-02-03",
				"situacao":         int64(1),
				"cliente":          map[string]any{"id": int64(800), "nome": "Ada"},
				"valorTotalPedido": 12.5,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, err := reader.Page(ctx, "acc-a", tc.resource, "summary", 10, 0)
			if err != nil {
				t.Fatal(err)
			}
			if page.HasMore {
				t.Fatalf("%s: HasMore with one row", tc.resource)
			}
			if len(page.Items) != 1 {
				t.Fatalf("%s: items = %d, want 1", tc.resource, len(page.Items))
			}
			got := page.Items[0]
			if got.RemoteID != tc.remoteID {
				t.Fatalf("%s: remote id = %q, want %q", tc.resource, got.RemoteID, tc.remoteID)
			}
			if got.ObservedAt == "" {
				t.Fatalf("%s: empty observed_at", tc.resource)
			}
			if _, err := time.Parse(time.RFC3339, got.ObservedAt); err != nil {
				t.Fatalf("%s: observed_at %q is not RFC 3339: %v", tc.resource, got.ObservedAt, err)
			}
			if !reflect.DeepEqual(got.Fields, tc.wantSummary) {
				t.Fatalf("%s: summary = %#v, want %#v", tc.resource, got.Fields, tc.wantSummary)
			}
			record, found, err := reader.Record(ctx, "acc-a", tc.resource, tc.remoteID, "summary")
			if err != nil {
				t.Fatal(err)
			}
			if !found {
				t.Fatalf("%s: record %s not found", tc.resource, tc.remoteID)
			}
			if !reflect.DeepEqual(record.Fields, tc.wantSummary) {
				t.Fatalf("%s: record = %#v, want %#v", tc.resource, record.Fields, tc.wantSummary)
			}
			full, found, err := reader.Record(ctx, "acc-a", tc.resource, tc.remoteID, "full")
			if err != nil {
				t.Fatal(err)
			}
			if !found {
				t.Fatalf("%s: full record %s not found", tc.resource, tc.remoteID)
			}
			if len(full.Fields) <= len(tc.wantSummary) {
				t.Fatalf("%s: full keys %d, want more than summary keys %d: %#v", tc.resource, len(full.Fields), len(tc.wantSummary), fieldKeys(full.Fields))
			}
			if _, present := full.Fields["account_id"]; present {
				t.Fatalf("%s: full view leaks account_id", tc.resource)
			}
		})
	}
}

func TestReaderPagination(t *testing.T) {
	database := openReaderDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	for _, id := range []int64{3, 1, 2} {
		product := json.RawMessage(`{"id": ` + itoa(id) + `, "sku": "SKU-` + itoa(id) + `", "descricao": "Widget", "tipo": "S", "situacao": "A"}`)
		mustWrite(t, mustResult(replicaingest.WriteProductList(ctx, database, "acc-a", product, now)))
	}
	reader, err := New(database)
	if err != nil {
		t.Fatal(err)
	}
	first, err := reader.Page(ctx, "acc-a", "products", "summary", 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || !first.HasMore {
		t.Fatalf("first page = %d items hasMore=%v, want 2 items hasMore=true", len(first.Items), first.HasMore)
	}
	if first.Items[0].RemoteID != "1" || first.Items[1].RemoteID != "2" {
		t.Fatalf("first page order = %q %q, want 1 2", first.Items[0].RemoteID, first.Items[1].RemoteID)
	}
	if first.Limit != 2 || first.Offset != 0 {
		t.Fatalf("first page limit/offset = %d/%d, want 2/0", first.Limit, first.Offset)
	}
	second, err := reader.Page(ctx, "acc-a", "products", "summary", 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Items) != 1 || second.HasMore {
		t.Fatalf("second page = %d items hasMore=%v, want 1 item hasMore=false", len(second.Items), second.HasMore)
	}
	if second.Items[0].RemoteID != "3" {
		t.Fatalf("second page id = %q, want 3", second.Items[0].RemoteID)
	}
}

// itoa renders an id for test JSON payloads.
func itoa(id int64) string {
	return strconv.FormatInt(id, 10)
}

func TestReaderNotFound(t *testing.T) {
	reader, _ := openSeededReader(t)
	ctx := context.Background()
	if _, found, err := reader.Record(ctx, "acc-a", "products", "999", "summary"); err != nil || found {
		t.Fatalf("missing record = found=%v err=%v, want found=false err=nil", found, err)
	}
	if _, found, err := reader.Record(ctx, "acc-a", "products", "not-an-id", "summary"); err != nil || found {
		t.Fatalf("invalid id = found=%v err=%v, want found=false err=nil", found, err)
	}
}

func TestReaderAccountIsolation(t *testing.T) {
	reader, _ := openSeededReader(t)
	ctx := context.Background()
	record, found, err := reader.Record(ctx, "acc-a", "products", "100", "summary")
	if err != nil || !found {
		t.Fatalf("acc-a record: found=%v err=%v", found, err)
	}
	if record.Fields["sku"] != "SKU-1" {
		t.Fatalf("acc-a sku = %v, want SKU-1", record.Fields["sku"])
	}
	other, found, err := reader.Record(ctx, "acc-b", "products", "100", "summary")
	if err != nil || !found {
		t.Fatalf("acc-b record: found=%v err=%v", found, err)
	}
	if other.Fields["sku"] != "SKU-OTHER" {
		t.Fatalf("acc-b sku = %v, want SKU-OTHER", other.Fields["sku"])
	}
	page, err := reader.Page(ctx, "acc-b", "products", "summary", 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Fields["sku"] != "SKU-OTHER" {
		t.Fatalf("acc-b page leaks acc-a rows: %#v", page.Items)
	}
	if _, found, err := reader.Record(ctx, "acc-b", "orders", "12", "summary"); err != nil || !found {
		t.Fatalf("acc-b order: found=%v err=%v", found, err)
	}
}

func TestReaderCoverage(t *testing.T) {
	reader, database := openSeededReader(t)
	ctx := context.Background()
	coverage, err := reader.Coverage(ctx, "acc-a", "products")
	if err != nil {
		t.Fatal(err)
	}
	if coverage.Status != "pending" || coverage.Complete || coverage.LastSuccessAt != "" {
		t.Fatalf("pending coverage = %#v, want Status=pending Complete=false empty LastSuccessAt", coverage)
	}
	if _, err := database.ExecContext(ctx,
		`INSERT INTO sync_progress(account_id, endpoint, stage, state, rows_done, last_success_at) VALUES('acc-a', 'products', 1, 'running', 3, '2026-09-15T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	coverage, err = reader.Coverage(ctx, "acc-a", "products")
	if err != nil {
		t.Fatal(err)
	}
	if coverage.Status != "running" || coverage.Complete {
		t.Fatalf("running coverage = %#v, want Status=running Complete=false", coverage)
	}
	if coverage.LastSuccessAt != "2026-09-15T12:00:00Z" {
		t.Fatalf("running last success = %q", coverage.LastSuccessAt)
	}
	if _, err := database.ExecContext(ctx,
		`UPDATE sync_progress SET state = 'done' WHERE account_id = 'acc-a' AND endpoint = 'products'`); err != nil {
		t.Fatal(err)
	}
	coverage, err = reader.Coverage(ctx, "acc-a", "products")
	if err != nil {
		t.Fatal(err)
	}
	if coverage.Status != "done" || !coverage.Complete {
		t.Fatalf("done coverage = %#v, want Status=done Complete=true", coverage)
	}
	other, err := reader.Coverage(ctx, "acc-b", "products")
	if err != nil {
		t.Fatal(err)
	}
	if other.Status != "pending" || other.Complete {
		t.Fatalf("acc-b coverage = %#v, want pending; progress leaked across accounts", other)
	}
}

func TestReaderOrdersValorTextFallback(t *testing.T) {
	database := openReaderDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	list := json.RawMessage(`{"id": 42, "numeroPedido": 9, "situacao": 3, "dataCriacao": "2024-03-04", "valor": "123.45"}`)
	mustWrite(t, mustResult(replicaingest.WriteOrderList(ctx, database, "acc-a", list, now)))
	reader, err := New(database)
	if err != nil {
		t.Fatal(err)
	}
	record, found, err := reader.Record(ctx, "acc-a", "orders", "42", "summary")
	if err != nil || !found {
		t.Fatalf("order 42: found=%v err=%v", found, err)
	}
	if record.Fields["data"] != "2024-03-04" {
		t.Fatalf("data fallback = %v, want 2024-03-04", record.Fields["data"])
	}
	if record.Fields["valorTotalPedido"] != 123.45 {
		t.Fatalf("valor fallback = %v, want 123.45", record.Fields["valorTotalPedido"])
	}
	if _, present := record.Fields["cliente"]; present {
		t.Fatalf("cliente without cliente_id: %#v", record.Fields)
	}
}

func TestReaderErrors(t *testing.T) {
	if _, err := New(nil); err == nil {
		t.Fatal("New(nil) accepted")
	}
	reader, _ := openSeededReader(t)
	ctx := context.Background()
	if _, err := reader.Page(ctx, "acc-a", "invoices", "summary", 10, 0); err == nil {
		t.Fatal("unknown resource accepted")
	}
	if _, err := reader.Page(ctx, "acc-a", "products", "brief", 10, 0); err == nil {
		t.Fatal("unknown view accepted")
	}
	if _, err := reader.Page(ctx, "", "products", "summary", 10, 0); err == nil {
		t.Fatal("empty account accepted")
	}
	if _, err := reader.Page(ctx, "acc-a", "products", "summary", -1, 0); err == nil {
		t.Fatal("negative limit accepted")
	}
	if _, err := reader.Page(ctx, "acc-a", "products", "summary", 10, -1); err == nil {
		t.Fatal("negative offset accepted")
	}
	if _, _, err := reader.Record(ctx, "acc-a", "nope", "1", "summary"); err == nil {
		t.Fatal("record unknown resource accepted")
	}
	if _, _, err := reader.Record(ctx, "", "products", "1", "summary"); err == nil {
		t.Fatal("record empty account accepted")
	}
	if _, err := reader.Coverage(ctx, "acc-a", "nope"); err == nil {
		t.Fatal("coverage unknown resource accepted")
	}
}
