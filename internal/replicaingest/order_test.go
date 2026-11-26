package replicaingest

import (
	"context"
	"database/sql"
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
func TestOrderDetailReplacement(test *testing.T) {
	db := openTestDB(test)
	ctx := context.Background()
	now := time.Now()
	list := json.RawMessage(`{"id":12,"situacao":3,"valor":"1"}`)
	if _, err := WriteOrderList(ctx, db, "acc-a", list, now); err != nil {
		test.Fatal(err)
	}
	detail := json.RawMessage(`{"id":12,"situacao":3,"valorTotalPedido":12.345,"itens":[{"produto":{"id":100},"quantidade":2,"valorUnitario":3.25}],"pagamento":{"parcelas":[{"valor":1.5}]},"pagamentosIntegrados":[{"valor":1}],"marcadores":[{"descricao":"test"}]}`)
	orderDetail, _, err := MapOrderDetail(detail)
	if err != nil || len(orderDetail.Items) != 1 || len(orderDetail.Markers) != 1 {
		test.Fatalf("detail: %+v %v", orderDetail, err)
	}
	if _, err = WriteOrderDetail(ctx, db, "acc-a", detail, now); err != nil {
		test.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM orders WHERE id=12 AND detail_state='detail' AND valor_total_pedido_cents=1235 AND list_seen_at IS NOT NULL", "SELECT count(*) FROM products WHERE id=100 AND is_stub=1", "SELECT count(*) FROM order_items WHERE order_id=12 AND position=0 AND product_id=100 AND valor_unitario_cents=325", "SELECT count(*) FROM order_installments WHERE order_id=12 AND installment=0", "SELECT count(*) FROM order_integrated_payments WHERE order_id=12", "SELECT count(*) FROM order_markers WHERE order_id=12"} {
		if count(test, db, query) != 1 {
			test.Fatalf("failed: %s", query)
		}
	}
	if _, err := WriteOrderList(ctx, db, "acc-a", list, now); err != nil {
		test.Fatal(err)
	}
	if count(test, db, "SELECT count(*) FROM orders WHERE id=12 AND detail_state='detail'") != 1 || count(test, db, "SELECT count(*) FROM order_items WHERE order_id=12") != 1 {
		test.Fatal("list destroyed detail")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO order_items(account_id,order_id,position) VALUES('acc-b',12,0)"); err == nil {
		test.Fatal("cross-account reference accepted")
	}
	bad := json.RawMessage(`{"id":12,"valorTotalPedido":"bad","itens":[],"marcadores":[]}`)
	res, err := WriteOrderDetail(ctx, db, "acc-a", bad, now)
	if err != nil {
		test.Fatal(err)
	}
	found := false
	for _, text := range res.Skipped {
		if text == "valorTotalPedido" {
			found = true
		}
	}
	if !found {
		test.Fatal("bad money not counted")
	}
	if count(test, db, "SELECT count(*) FROM orders WHERE id=12 AND valor_total_pedido_cents IS NULL") != 1 {
		test.Fatal("bad money not NULL")
	}
	for _, table := range []string{"order_items", "order_installments", "order_integrated_payments", "order_markers"} {
		if count(test, db, "SELECT count(*) FROM "+table+" WHERE order_id=12") != 0 {
			test.Fatalf("%s not replaced", table)
		}
	}
}
func TestOrderCustomerSnapshot(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	detail := json.RawMessage(`{"id":42,"cliente":{"id":19,"nome":"Cliente","codigo":"C1","tipoPessoa":"F","cpfCnpj":"123","endereco":{"endereco":"Rua","numero":"2"}}}`)
	if _, err := WriteOrderDetail(ctx, db, "acc-a", detail, testNow); err != nil {
		t.Fatal(err)
	}
	list := json.RawMessage(`{"id":42,"cliente":{"nome":null,"endereco":{"numero":null}}}`)
	if _, err := WriteOrderList(ctx, db, "acc-a", list, testNow); err != nil {
		t.Fatal(err)
	}
	var id int64
	var name, code, person, tax, street, number sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT cliente_id, cliente_nome, cliente_codigo, cliente_tipo_pessoa, cliente_cpf_cnpj, cliente_endereco_endereco, cliente_endereco_numero FROM orders WHERE account_id=? AND id=?`, "acc-a", 42).Scan(&id, &name, &code, &person, &tax, &street, &number); err != nil {
		t.Fatal(err)
	}
	if id != 19 || name.Valid || number.Valid || code.String != "C1" || person.String != "F" || tax.String != "123" || street.String != "Rua" {
		t.Fatalf("snapshot: %d %v %v %v %v %v %v", id, name, code, person, tax, street, number)
	}
	var contactName sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT nome FROM contacts WHERE account_id=? AND id=?`, "acc-a", 19).Scan(&contactName); err != nil || contactName.Valid {
		t.Fatalf("snapshot merged into contact: %v %v", contactName, err)
	}
}
func TestOrderEmbeddedReferenceSnapshots(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	raw := json.RawMessage(`{"id":51,"ecommerce":{"id":2,"nome":"Loja","canalVenda":"Web"},"vendedor":{"id":3,"nome":"Vendedora"},"transportador":{"id":4,"nome":"Transportadora","formaEnvio":{"id":5,"nome":"Envio"},"formaFrete":{"id":6,"nome":"Frete"}},"pagamento":{"formaRecebimento":{"id":7,"nome":"Forma"},"meioPagamento":{"id":8,"nome":"Meio"},"categoria":{"id":9,"descricao":"Receita"},"parcelas":[{"formaRecebimento":{"id":7,"nome":"Parcela forma"},"meioPagamento":{"id":8,"nome":"Parcela meio"}}]},"itens":[{"produto":{"id":10,"sku":"SNAP","descricao":"Produto vendido","tipo":"P"},"quantidade":2,"valorUnitario":12.5}]}`)
	if _, err := WriteOrderDetail(ctx, db, "acc-a", raw, testNow); err != nil {
		t.Fatal(err)
	}
	var ecommerce, channel, seller, carrier, shipping, freight, method, mean, category string
	if err := db.QueryRowContext(ctx, `SELECT ecommerce_nome,ecommerce_canal_venda,vendedor_nome,transportador_nome,transportador_forma_envio_nome,transportador_forma_frete_nome,pagamento_forma_recebimento_nome,pagamento_meio_pagamento_nome,pagamento_categoria_descricao FROM orders WHERE account_id=? AND id=?`, "acc-a", 51).Scan(&ecommerce, &channel, &seller, &carrier, &shipping, &freight, &method, &mean, &category); err != nil {
		t.Fatal(err)
	}
	if ecommerce != "Loja" || channel != "Web" || seller != "Vendedora" || carrier != "Transportadora" || shipping != "Envio" || freight != "Frete" || method != "Forma" || mean != "Meio" || category != "Receita" {
		t.Fatalf("header snapshots: %q %q %q %q %q %q %q %q %q", ecommerce, channel, seller, carrier, shipping, freight, method, mean, category)
	}
	var sku, description, kind, installmentMethod, installmentMean string
	if err := db.QueryRowContext(ctx, `SELECT produto_sku,produto_descricao,produto_tipo FROM order_items WHERE account_id=? AND order_id=? AND position=0`, "acc-a", 51).Scan(&sku, &description, &kind); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT forma_recebimento_nome,meio_pagamento_nome FROM order_installments WHERE account_id=? AND order_id=? AND installment=0`, "acc-a", 51).Scan(&installmentMethod, &installmentMean); err != nil {
		t.Fatal(err)
	}
	if sku != "SNAP" || description != "Produto vendido" || kind != "P" || installmentMethod != "Parcela forma" || installmentMean != "Parcela meio" {
		t.Fatalf("child snapshots: %q %q %q %q %q", sku, description, kind, installmentMethod, installmentMean)
	}
	list := json.RawMessage(`{"id":51,"ecommerce":{"nome":null},"vendedor":{"nome":null}}`)
	if _, err := WriteOrderList(ctx, db, "acc-a", list, testNextDayNow); err != nil {
		t.Fatal(err)
	}
	var cleared, preserved sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT ecommerce_nome,ecommerce_canal_venda FROM orders WHERE account_id=? AND id=?`, "acc-a", 51).Scan(&cleared, &preserved); err != nil || cleared.Valid || preserved.String != "Web" {
		t.Fatalf("null and absent: %v %v %v", cleared, preserved, err)
	}
}
