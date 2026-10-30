package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteInvoiceLink(t *testing.T) {
	db := openTestDB(t)
	if _, err := WriteInvoiceLink(context.Background(), db, "acc-a", 5, json.RawMessage(`{"link":"https://example.test/invoice"}`), testNow); err != nil {
		t.Fatal(err)
	}
	var link string
	if err := db.QueryRow(`SELECT link FROM invoices WHERE account_id='acc-a' AND id=5`).Scan(&link); err != nil || link != "https://example.test/invoice" {
		t.Fatalf("invoice link mismatch: %v", err)
	}
}
