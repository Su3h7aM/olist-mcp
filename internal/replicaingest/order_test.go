package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestOrderListMapperAndWriter(test *testing.T) {
	raw := json.RawMessage(`{"id":42,"numeroPedido":12,"situacao":3,"dataPrevista":"2024-01-02","valor":"123.45","cliente":{"id":4},"ecommerce":{"id":8},"transportador":{"id":9,"formaEnvio":{"id":10}}}`)
	row, _, err := MapOrderList(raw)
	if err != nil {
		test.Fatal(err)
	}
	if row.ID != 42 || row.Situacao == nil || *row.Situacao != 3 || row.DataPrevista == nil || *row.DataPrevista != "2024-01-02" {
		test.Fatalf("unexpected mapping: %+v", row)
	}
	db := openTestDB(test)
	ctx := context.Background()
	if _, err := WriteOrderList(ctx, db, "acc-a", raw, time.Now()); err != nil {
		test.Fatal(err)
	}
	if count(test, db, "SELECT count(*) FROM orders WHERE account_id='acc-a' AND id=42 AND cliente_id=4 AND ecommerce_id=8 AND transportador_forma_envio_id=10 AND valor_text='123.45' AND list_seen_at IS NOT NULL") != 1 {
		test.Fatal("order not written")
	}
	if count(test, db, "SELECT count(*) FROM contacts WHERE account_id='acc-a' AND id=4 AND is_stub=1") != 1 {
		test.Fatal("missing contact stub")
	}
	if _, err := WriteOrderList(ctx, db, "acc-a", json.RawMessage(`{"id":43,"situacao":99}`), time.Now()); err == nil {
		test.Fatal("invalid situacao accepted")
	}
	if count(test, db, "SELECT count(*) FROM orders WHERE id=43") != 0 {
		test.Fatal("invalid order written")
	}
}
func TestOrderDetailReplacement(test2 *testing.T) {
	db := openTestDB(test2)
	ctx := context.Background()
	now := time.Now()
	list := json.RawMessage(`{"id":12,"situacao":3,"valor":"1"}`)
	if _, err := WriteOrderList(ctx, db, "acc-a", list, now); err != nil {
		test2.Fatal(err)
	}
	detail := json.RawMessage(`{"id":12,"situacao":3,"valorTotalPedido":12.345,"itens":[{"produto":{"id":100},"quantidade":2,"valorUnitario":3.25}],"pagamento":{"parcelas":[{"valor":1.5}]},"pagamentosIntegrados":[{"valor":1}],"marcadores":[{"descricao":"test"}]}`)
	detail2, _, err := MapOrderDetail(detail)
	if err != nil || len(detail2.Items) != 1 || len(detail2.Markers) != 1 {
		test2.Fatalf("detail: %+v %v", detail2, err)
	}
	if _, err = WriteOrderDetail(ctx, db, "acc-a", detail, now); err != nil {
		test2.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM orders WHERE id=12 AND detail_state='detail' AND valor_total_pedido_cents=1235 AND list_seen_at IS NOT NULL", "SELECT count(*) FROM products WHERE id=100 AND is_stub=1", "SELECT count(*) FROM order_items WHERE order_id=12 AND position=0 AND product_id=100 AND valor_unitario_cents=325", "SELECT count(*) FROM order_installments WHERE order_id=12 AND installment=0", "SELECT count(*) FROM order_integrated_payments WHERE order_id=12", "SELECT count(*) FROM order_markers WHERE order_id=12"} {
		if count(test2, db, query) != 1 {
			test2.Fatalf("failed: %s", query)
		}
	}
	if _, err := WriteOrderList(ctx, db, "acc-a", list, now); err != nil {
		test2.Fatal(err)
	}
	if count(test2, db, "SELECT count(*) FROM orders WHERE id=12 AND detail_state='detail'") != 1 || count(test2, db, "SELECT count(*) FROM order_items WHERE order_id=12") != 1 {
		test2.Fatal("list destroyed detail")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO order_items(account_id,order_id,position) VALUES('acc-b',12,0)"); err == nil {
		test2.Fatal("cross-account reference accepted")
	}
	bad := json.RawMessage(`{"id":12,"valorTotalPedido":"bad","itens":[],"marcadores":[]}`)
	res, err := WriteOrderDetail(ctx, db, "acc-a", bad, now)
	if err != nil {
		test2.Fatal(err)
	}
	found := false
	for _, text := range res.Skipped {
		if text == "valorTotalPedido" {
			found = true
		}
	}
	if !found {
		test2.Fatal("bad money not counted")
	}
	if count(test2, db, "SELECT count(*) FROM orders WHERE id=12 AND valor_total_pedido_cents IS NULL") != 1 {
		test2.Fatal("bad money not NULL")
	}
	for _, table := range []string{"order_items", "order_installments", "order_integrated_payments", "order_markers"} {
		if count(test2, db, "SELECT count(*) FROM "+table+" WHERE order_id=12") != 0 {
			test2.Fatalf("%s not replaced", table)
		}
	}
}
