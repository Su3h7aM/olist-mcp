package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"
)

func TestReferenceWriters(t *testing.T) {
	writers := []func(context.Context, *sql.DB, string, json.RawMessage, time.Time) (Result, error){WriteReferencePriceList, WriteReferencePaymentMethod, WriteReferenceReceiptMethod, WriteReferenceShippingMethod, WriteReferenceIntermediary, WriteReferenceRevenueCategory}
	for i, tc := range refListCases {
		t.Run(tc.name, func(t *testing.T) {
			db := purchaseDB(t)
			now := time.Now()
			_, err := writers[i](context.Background(), db, "a", json.RawMessage(tc.real), now)
			if err != nil {
				t.Fatal(err)
			}
			refListExpect(t, db, tc, "a", 0, nowText(now))
		})
	}
}
func TestReferenceGatewayAndPurchase(t *testing.T) {
	db := purchaseDB(t)
	ctx := context.Background()
	now := time.Now()
	_, err := WriteReferenceShippingMethod(ctx, db, "a", json.RawMessage(`{"id":5,"nome":"A","tipo":"1","situacao":"1","gatewayLogistico":{"id":9,"nome":"G"}}`), now)
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if err = db.QueryRow(`SELECT nome FROM shipping_gateways WHERE account_id='a' AND id=9`).Scan(&name); err != nil || name != "G" {
		t.Fatalf("gateway %q %v", name, err)
	}
	_, err = WriteReferencePurchaseOrder(ctx, db, "a", json.RawMessage(`{"id":1,"numero":"2","data":"2024-01-01","contato":{"id":2,"nome":"N","endereco":{"municipio":"X"}},"categoria":{"id":3,"nome":"C"},"itens":[{"produto":{"id":4,"tipo":"P"},"quantidade":2,"preco":5,"ipi":1,"gtin":"123"}]}`), now)
	if err != nil {
		t.Fatal(err)
	}
	var cents int
	if err = db.QueryRow(`SELECT unit_price_cents FROM purchase_order_item WHERE account_id='a' AND purchase_order_id=1`).Scan(&cents); err != nil || cents != 500 {
		t.Fatalf("item %d %v", cents, err)
	}
	if err = db.QueryRow(`SELECT produto_tipo FROM purchase_order_item WHERE account_id='a' AND purchase_order_id=1`).Scan(&name); err != nil || name != "P" {
		t.Fatalf("product kind %q %v", name, err)
	}
	if err = db.QueryRow(`SELECT contato_endereco_municipio FROM purchase_order WHERE account_id='a' AND id=1`).Scan(&name); err != nil || name != "X" {
		t.Fatalf("contact snapshot %q %v", name, err)
	}
}
