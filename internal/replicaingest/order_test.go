package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func TestOrderListMapperAndWriter(t *testing.T) {
	raw := json.RawMessage(`{"id":42,"numeroPedido":12,"situacao":3,"dataPrevista":"2024-01-02","valor":"123.45","cliente":{"id":4},"ecommerce":{"id":8},"transportador":{"id":9,"formaEnvio":{"id":10}}}`)
	r, _, err := MapOrderList(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != 42 || r.Situacao == nil || *r.Situacao != 3 || r.DataPrevista == nil || *r.DataPrevista != "2024-01-02" {
		t.Fatalf("unexpected mapping: %+v", r)
	}
	db := openTestDB(t)
	ctx := context.Background()
	if _, err := WriteOrderList(ctx, db, "acc-a", raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT count(*) FROM orders WHERE account_id='acc-a' AND id=42 AND cliente_id=4 AND ecommerce_id=8 AND transportador_forma_envio_id=10 AND valor_text='123.45' AND list_seen_at IS NOT NULL") != 1 {
		t.Fatal("order not written")
	}
	if count(t, db, "SELECT count(*) FROM contacts WHERE account_id='acc-a' AND id=4 AND is_stub=1") != 1 {
		t.Fatal("missing contact stub")
	}
	if _, err := WriteOrderList(ctx, db, "acc-a", json.RawMessage(`{"id":43,"situacao":99}`), time.Now()); err == nil {
		t.Fatal("invalid situacao accepted")
	}
	if count(t, db, "SELECT count(*) FROM orders WHERE id=43") != 0 {
		t.Fatal("invalid order written")
	}
}
func TestOrderDetailReplacement(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	now := time.Now()
	list := json.RawMessage(`{"id":12,"situacao":3,"valor":"1"}`)
	if _, err := WriteOrderList(ctx, db, "acc-a", list, now); err != nil {
		t.Fatal(err)
	}
	detail := json.RawMessage(`{"id":12,"situacao":3,"valorTotalPedido":12.345,"itens":[{"produto":{"id":100},"quantidade":2,"valorUnitario":3.25}],"pagamento":{"parcelas":[{"valor":1.5}]},"pagamentosIntegrados":[{"valor":1}],"marcadores":[{"descricao":"test"}]}`)
	d, _, err := MapOrderDetail(detail)
	if err != nil || len(d.Items) != 1 || len(d.Markers) != 1 {
		t.Fatalf("detail: %+v %v", d, err)
	}
	if _, err = WriteOrderDetail(ctx, db, "acc-a", detail, now); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"SELECT count(*) FROM orders WHERE id=12 AND detail_state='detail' AND valor_total_pedido_cents=1235 AND list_seen_at IS NOT NULL", "SELECT count(*) FROM products WHERE id=100 AND is_stub=1", "SELECT count(*) FROM order_items WHERE order_id=12 AND position=0 AND product_id=100 AND valor_unitario_cents=325", "SELECT count(*) FROM order_installments WHERE order_id=12 AND installment=0", "SELECT count(*) FROM order_integrated_payments WHERE order_id=12", "SELECT count(*) FROM order_markers WHERE order_id=12"} {
		if count(t, db, q) != 1 {
			t.Fatalf("failed: %s", q)
		}
	}
	if _, err := WriteOrderList(ctx, db, "acc-a", list, now); err != nil {
		t.Fatal(err)
	}
	if count(t, db, "SELECT count(*) FROM orders WHERE id=12 AND detail_state='detail'") != 1 || count(t, db, "SELECT count(*) FROM order_items WHERE order_id=12") != 1 {
		t.Fatal("list destroyed detail")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO order_items(account_id,order_id,position) VALUES('acc-b',12,0)"); err == nil {
		t.Fatal("cross-account reference accepted")
	}
	bad := json.RawMessage(`{"id":12,"valorTotalPedido":"bad","itens":[],"marcadores":[]}`)
	res, err := WriteOrderDetail(ctx, db, "acc-a", bad, now)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range res.Skipped {
		if s == "valorTotalPedido" {
			found = true
		}
	}
	if !found {
		t.Fatal("bad money not counted")
	}
	if count(t, db, "SELECT count(*) FROM orders WHERE id=12 AND valor_total_pedido_cents IS NULL") != 1 {
		t.Fatal("bad money not NULL")
	}
	for _, table := range []string{"order_items", "order_installments", "order_integrated_payments", "order_markers"} {
		if count(t, db, "SELECT count(*) FROM "+table+" WHERE order_id=12") != 0 {
			t.Fatalf("%s not replaced", table)
		}
	}
}
