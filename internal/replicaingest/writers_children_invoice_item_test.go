package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteInvoiceItemDetail(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.Exec(`INSERT INTO invoices(account_id,id) VALUES('acc-a',5)`); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"id":7,"idProduto":9,"codigo":"ABC","descricao":"Item","quantidade":2,"valorUnitario":1.5,"pis":{"valorImposto":0.2},"ibsCbsIs":{"cstIbsCbs":"000","valorImpostoCbs":0.4}}`)
	if _, err := WriteInvoiceItemDetail(context.Background(), db, "acc-a", 5, 7, raw, testNow); err != nil {
		t.Fatal(err)
	}
	var codigo string
	var unit, pis, cbs int
	if err := db.QueryRow(`SELECT codigo,valor_unitario_cents,pis_valor_imposto_cents,ibscbsis_valor_cbs_cents FROM invoice_item_details WHERE account_id='acc-a' AND invoice_id=5 AND item_id=7`).Scan(&codigo, &unit, &pis, &cbs); err != nil || codigo != "ABC" || unit != 150 || pis != 20 || cbs != 40 {
		t.Fatalf("item: %s %d %d %d %v", codigo, unit, pis, cbs, err)
	}
}

func TestInvoiceItemDetailSurvivesParentReplacement(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := WriteInvoiceList(ctx, db, "acc-a", json.RawMessage(`{"id":5,"itens":[{"idItem":7}]}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteInvoiceItemDetail(ctx, db, "acc-a", 5, 7, json.RawMessage(`{"id":7,"pis":{"valorImposto":0.2}}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteInvoiceList(ctx, db, "acc-a", json.RawMessage(`{"id":5,"itens":[{"idItem":7,"descricao":"new"}]}`), testNextDayNow); err != nil {
		t.Fatal(err)
	}
	var cents int
	if err := db.QueryRow(`SELECT pis_valor_imposto_cents FROM invoice_item_details WHERE account_id='acc-a' AND invoice_id=5 AND item_id=7`).Scan(&cents); err != nil || cents != 20 {
		t.Fatalf("item detail lost: %d %v", cents, err)
	}
}
