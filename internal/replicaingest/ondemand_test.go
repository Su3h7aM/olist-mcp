package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaread"
)

// saveOnDemandDB opens a temp-file replica database with a reader over it.
func saveOnDemandDB(test *testing.T) (*sql.DB, *replicaread.Reader) {
	test.Helper()
	db := openTestDB(test)
	reader := replicaread.New(db)
	return db, reader
}

func TestSaveOnDemandProductIsReadable(t *testing.T) {
	db, reader := saveOnDemandDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	payload := json.RawMessage(`{"id": 100, "sku": "SKU-1", "descricao": "Widget", "tipo": "S", "situacao": "A", "unidade": "un"}`)
	if err := SaveOnDemand(ctx, db, "acc-a", "produtos", "100", payload, now); err != nil {
		t.Fatal(err)
	}
	record, found, err := reader.Record(ctx, "acc-a", "produtos", "100")
	if err != nil || !found {
		t.Fatalf("saved product: found=%v err=%v", found, err)
	}
	var product struct {
		ID  int64  `json:"id"`
		SKU string `json:"sku"`
	}
	if err := json.Unmarshal(record, &product); err != nil || product.ID != 100 || product.SKU != "SKU-1" {
		t.Fatalf("record = %s: %v", record, err)
	}
	// The other account must not see the row.
	if _, found, err := reader.Record(ctx, "acc-b", "produtos", "100"); err != nil || found {
		t.Fatalf("acc-b: found=%v err=%v", found, err)
	}
}

func TestSaveOnDemandRoutesEachResource(t *testing.T) {
	db, reader := saveOnDemandDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	contact := json.RawMessage(`{"id": 800, "nome": "Ada", "tipoPessoa": "F"}`)
	if err := SaveOnDemand(ctx, db, "acc-a", "contatos", "800", contact, now); err != nil {
		t.Fatal(err)
	}
	if _, found, err := reader.Record(ctx, "acc-a", "contatos", "800"); err != nil || !found {
		t.Fatalf("saved contact: found=%v err=%v", found, err)
	}
	order := json.RawMessage(`{"id": 12, "numeroPedido": 7, "situacao": 1}`)
	if err := SaveOnDemand(ctx, db, "acc-a", "pedidos", "12", order, now); err != nil {
		t.Fatal(err)
	}
	record, found, err := reader.Record(ctx, "acc-a", "pedidos", "12")
	if err != nil || !found {
		t.Fatalf("saved order: found=%v err=%v", found, err)
	}
	var saved struct {
		NumeroPedido int64 `json:"numeroPedido"`
	}
	if err := json.Unmarshal(record, &saved); err != nil || saved.NumeroPedido != 7 {
		t.Fatalf("order = %s: %v", record, err)
	}
}

func TestSaveOnDemandRejects(t *testing.T) {
	db, _ := saveOnDemandDB(t)
	ctx := context.Background()
	now := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
	payload := json.RawMessage(`{"id": 100, "descricao": "Widget"}`)
	for name, tc := range map[string]struct {
		account  string
		resource string
		remoteID string
		raw      json.RawMessage
	}{
		"unknown resource": {"acc-a", "invoices", "100", payload},
		"empty account":    {"", "produtos", "100", payload},
		"empty remote id":  {"acc-a", "produtos", "", payload},
		"bad remote id":    {"acc-a", "produtos", "abc", payload},
		"mismatched id":    {"acc-a", "produtos", "101", payload},
		"missing id":       {"acc-a", "produtos", "100", json.RawMessage(`{"descricao": "Widget"}`)},
		"broken json":      {"acc-a", "produtos", "100", json.RawMessage(`{`)},
	} {
		if err := SaveOnDemand(ctx, db, tc.account, tc.resource, tc.remoteID, tc.raw, now); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// A string id in canonical form matches the numeric payload id.
	if err := SaveOnDemand(ctx, db, "acc-a", "produtos", " 100 ", payload, now); err != nil {
		t.Fatalf("canonical id rejected: %v", err)
	}
	// The rejected writes above stored nothing real except the one accepted
	// retry: exactly one product row exists.
	var realRows int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM products WHERE account_id = 'acc-a' AND id = 100 AND is_stub = 0").Scan(&realRows); err != nil {
		t.Fatal(err)
	}
	if realRows != 1 {
		t.Fatalf("real rows = %d, want 1", realRows)
	}
	var other int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM products WHERE account_id = 'acc-a' AND id = 101").Scan(&other); err != nil {
		t.Fatal(err)
	}
	if other != 0 {
		t.Fatalf("mismatched id stored a row for 101")
	}
}
