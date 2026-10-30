package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteDocumentMarkers(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	for _, tc := range []struct{ kind, parent, table, column string }{{"purchase", "purchase_order", "purchase_order_markers", "order_id"}, {"order", "orders", "order_markers", "order_id"}, {"invoice", "invoices", "invoice_markers", "invoice_id"}} {
		t.Run(tc.kind, func(t *testing.T) {
			if _, err := db.Exec(`INSERT INTO ` + tc.parent + `(account_id,id) VALUES('acc-a',1)`); err != nil {
				t.Fatal(err)
			}
			if _, err := WriteDocumentMarkers(ctx, db, "acc-a", 1, tc.kind, json.RawMessage(`[{"descricao":"Urgent"}]`)); err != nil {
				t.Fatal(err)
			}
			var name string
			if err := db.QueryRow(`SELECT descricao FROM ` + tc.table + ` WHERE account_id='acc-a' AND ` + tc.column + `=1`).Scan(&name); err != nil || name != "Urgent" {
				t.Fatalf("marker %s: %v", name, err)
			}
		})
	}
}
