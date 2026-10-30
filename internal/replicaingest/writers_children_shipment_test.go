package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteShipmentLabels(t *testing.T) {
	db := openTestDB(t)
	for _, id := range []int64{0, 8} {
		if _, err := WriteShipmentLabels(context.Background(), db, "acc-a", 5, id, json.RawMessage(`{"urls":["https://example.test/label"]}`), testNow); err != nil {
			t.Fatal(err)
		}
	}
	if count(t, db, `SELECT count(*) FROM shipment_group_labels WHERE account_id='acc-a' AND shipment_group_id=5`) != 1 {
		t.Fatal("missing group label")
	}
	if count(t, db, `SELECT count(*) FROM shipment_labels WHERE account_id='acc-a' AND shipment_group_id=5 AND shipment_id=8`) != 1 {
		t.Fatal("missing shipment label")
	}
}
