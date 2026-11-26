package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

// invoiceQueryRow reads the invoice header columns under test.
func invoiceQueryRow(test *testing.T, db *sql.DB, account string, id int64) map[string]any {
	test.Helper()
	cols := []string{"numero", "tipo", "situacao", "finalidade", "observacoes", "valor_cents", "valor_nota_com_impostos_cents", "origem_tipo", "origem_id", "cliente_id", "ecommerce_numero_pedido_ecommerce", "detail_state", "is_stub", "list_seen_at", "detail_synced_at"}
	row := db.QueryRowContext(context.Background(), "SELECT numero, tipo, situacao, finalidade, observacoes, valor_cents, valor_nota_com_impostos_cents, origem_tipo, origem_id, cliente_id, ecommerce_numero_pedido_ecommerce, detail_state, is_stub, list_seen_at, detail_synced_at FROM invoices WHERE account_id = ? AND id = ?", account, id)
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for index := range vals {
		ptrs[index] = &vals[index]
	}
	if err := row.Scan(ptrs...); err != nil {
		test.Fatal(err)
	}
	out := map[string]any{}
	for index, col := range cols {
		out[col] = vals[index]
	}
	return out
}

func invoiceChildCount(test *testing.T, db *sql.DB, table string, account string, id int64) int {
	test.Helper()
	return count(test, db, "SELECT count(*) FROM "+table+" WHERE account_id = ? AND invoice_id = ?", account, id)
}

func TestInvoiceListThenDetail(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	list := json.RawMessage(`{
		"id": 500, "numero": "123", "serie": "1", "tipo": "S", "situacao": "1",
		"chaveAcesso": "CHAVE", "dataEmissao": "2024-03-01", "dataPrevista": "2024-03-10",
		"cliente": {"id": 600, "nome": "Cli", "email": "c@example.com"},
		"enderecoEntrega": {"endereco": "Rua A", "numero": "10", "municipio": "SP", "uf": "SP"},
		"valor": 100.5, "valorProdutos": 90, "valorFrete": 10.5,
		"vendedor": {"id": 61, "nome": "Vend"},
		"idFormaEnvio": 71, "idFormaFrete": 72,
		"codigoRastreamento": "TRK", "urlRastreamento": "http://x", "fretePorConta": "R",
		"qtdVolumes": 2, "pesoBruto": 1.5, "pesoLiquido": 1.2,
		"ecommerce": {"id": 81, "nome": "Shop", "numeroPedidoEcommerce": "E1", "numeroPedidoCanalVenda": "C1", "canalVenda": "Web"},
		"origem": {"id": "900", "tipo": "venda", "bogus": 1},
		"itens": [{"idItem": 1, "descricao": "Deferred"}],
		"zzz": "drift"
	}`)
	res, err := WriteInvoiceList(ctx, db, "acc-a", list, testNow)
	if err != nil {
		test.Fatal(err)
	}
	if !has(res.Skipped, "zzz") || !has(res.Skipped, "origem.bogus") || has(res.Skipped, "cliente.email") || has(res.Skipped, "vendedor.nome") || has(res.Skipped, "ecommerce.nome") || has(res.Skipped, "ecommerce.canalVenda") {
		test.Fatalf("drift not reported: %v", res.Skipped)
	}
	got := invoiceQueryRow(test, db, "acc-a", 500)
	if got["numero"] != "123" || got["tipo"] != "S" || got["situacao"] != "1" {
		test.Fatalf("list row: %v", got)
	}
	if got["detail_state"] != "list" {
		test.Fatalf("list write must leave detail_state=list: %v", got["detail_state"])
	}
	if got["finalidade"] != nil || got["observacoes"] != nil || got["valor_nota_com_impostos_cents"] != nil {
		test.Fatalf("detail-only columns must be NULL after list: %v", got)
	}
	if got["origem_tipo"] != "venda" || got["origem_id"] != "900" {
		test.Fatalf("origem: %v", got)
	}
	if got["valor_cents"] != int64(10050) {
		test.Fatalf("valor rounding: %v", got["valor_cents"])
	}
	if got["list_seen_at"] != "2026-09-15T09:00:00-03:00" {
		test.Fatalf("list_seen_at: %v", got["list_seen_at"])
	}
	if accA := invoiceChildCount(test, db, "invoice_items", "acc-a", 500); accA != 1 {
		test.Fatalf("list write must not write children: %d", accA)
	}
	// A missing cliente creates a same-account stub.
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 600").Scan(&stub); err != nil || stub != 1 {
		test.Fatalf("cliente stub: %v %v", stub, err)
	}

	detail := json.RawMessage(`{
		"id": 500, "numero": "123", "serie": "1", "tipo": "S", "situacao": 6,
		"finalidade": "1", "regimeTributario": 1, "dataInclusao": "2024-03-02",
		"baseIcms": 80, "valorIcms": 14.4, "baseIcmsSt": 5, "valorIcmsSt": 1,
		"valorServicos": 0, "valorSeguro": 2, "valorOutras": 3, "valorIpi": 4,
		"valorIssqn": 5, "valorDesconto": 6, "valorFaturado": 100.5,
		"valorNotaComImpostos": 120.75, "valorBaseDiferimento": 7,
		"percentualICMSPartilhaDestino": 40.5, "valorTotalICMSFCPDestino": 8,
		"valorIPIDevolvido": 9, "tipoNotaCredito": "TC", "tipoNotaDebito": "TD",
		"valorTotalBCIBSCBS": 10, "valorTotalIBSUF": 11, "valorTotalCBS": 12,
		"observacoes": "obs", "condicaoPagamento": "avista",
		"idIntermediador": 91, "idNaturezaOperacao": 92,
		"idFormaPagamento": 93, "idMeioPagamento": 94,
		"transportador": {"nome": "Transp", "cpfCnpj": "123", "ie": "IE1", "endereco": "Rua T", "municipio": "SP", "uf": "SP"},
		"itens": [
			{"idItem": 1, "idProduto": 700, "codigo": "C1", "descricao": "Widget", "unidade": "un",
			 "quantidade": 2, "valorUnitario": 45, "valorTotal": 90, "cfop": "5102",
			 "naturezaOperacao": "Venda", "ncm": "1234", "tipo": "P",
			 "pesoBruto": 1.5, "pesoLiq": 1.2, "infoAdicional": "info", "obs": "o",
			 "origem": "0", "numeroPedidoCompra": "PC1", "numeroItemPedidoCompra": 3,
			 "gtin": "G1", "gtinEmbalagem": "G2", "valorFrete": 10.5,
			 "valorTotalComImpostos": 100.5,
			 "pis": {"valorImposto": 1.1}, "cofins": {"valorImposto": 2.2},
			 "ipi": {"valorImposto": 3.3}, "icms": {"valorImposto": 4.4},
			 "simples": {"valorImposto": 5.5},
			 "ibsCbsIs": {"cstIbsCbs": "CST", "cClassTribIbsCbs": "CLS", "valorImpostoCbs": 6.6, "valorImpostoIbsUf": 7.7}},
			{"idItem": 2, "descricao": "Service", "tipo": "S", "valorTotal": 10}
		],
		"parcelas": [
			{"dias": 30, "data": "2024-04-01", "valor": 60.25, "observacoes": "p1", "idFormaPagamento": "FP", "idMeioPagamento": "MP"},
			{"dias": 60, "data": "2024-05-01", "valor": 60.5}
		],
		"pagamentosIntegrados": [
			{"valor": 120.75, "tipoPagamento": 1, "cnpjIntermediador": "CNPJ", "codigoAutorizacao": "AUTH", "codigoBandeira": 2}
		],
		"marcadores": [{"descricao": "M1", "cor": "red"}]
	}`)
	if _, err := WriteInvoiceDetail(ctx, db, "acc-a", detail, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	got = invoiceQueryRow(test, db, "acc-a", 500)
	if got["situacao"] != "6" || got["finalidade"] != "1" {
		test.Fatalf("numeric codes stored as text: %v", got)
	}
	if got["observacoes"] != "obs" || got["valor_nota_com_impostos_cents"] != int64(12075) {
		test.Fatalf("detail fields: %v", got)
	}
	if got["numero"] != "123" || got["ecommerce_numero_pedido_ecommerce"] != "E1" {
		test.Fatalf("list fields kept: %v", got)
	}
	if got["detail_state"] != "detail" || got["detail_synced_at"] != "2026-09-16T09:00:00-03:00" {
		test.Fatalf("detail state: %v", got)
	}
	if accACount := invoiceChildCount(test, db, "invoice_items", "acc-a", 500); accACount != 2 {
		test.Fatalf("items: %d", accACount)
	}
	if installmentCount := invoiceChildCount(test, db, "invoice_installments", "acc-a", 500); installmentCount != 2 {
		test.Fatalf("installments: %d", installmentCount)
	}
	if integratedPaymentCount := invoiceChildCount(test, db, "invoice_integrated_payments", "acc-a", 500); integratedPaymentCount != 1 {
		test.Fatalf("integrated payments: %d", integratedPaymentCount)
	}
	if markerCount := invoiceChildCount(test, db, "invoice_markers", "acc-a", 500); markerCount != 1 {
		test.Fatalf("markers: %d", markerCount)
	}
	var itemDesc string
	if err := db.QueryRowContext(ctx, "SELECT descricao FROM invoice_items WHERE account_id = ? AND invoice_id = ? AND item_id = ?", "acc-a", 500, 1).Scan(&itemDesc); err != nil || itemDesc != "Widget" {
		test.Fatalf("item: %q %v", itemDesc, err)
	}
	var instRef string
	var instCents int64
	if err := db.QueryRowContext(ctx, "SELECT forma_pagamento_ref, valor_cents FROM invoice_installments WHERE account_id = 'acc-a' AND invoice_id = 500 AND position = 0").Scan(&instRef, &instCents); err != nil {
		test.Fatal(err)
	}
	if instRef != "FP" || instCents != 6025 {
		test.Fatalf("installment: %q %d", instRef, instCents)
	}
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 700").Scan(&stub); err != nil || stub != 1 {
		test.Fatalf("product stub: %v %v", stub, err)
	}
	fkClean(test, db)

	// A second detail replaces children instead of appending.
	updatedDetail := json.RawMessage(`{"id": 500, "itens": [{"idItem": 9, "descricao": "Only"}], "parcelas": []}`)
	if _, err := WriteInvoiceDetail(ctx, db, "acc-a", updatedDetail, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if replacedItemCount := invoiceChildCount(test, db, "invoice_items", "acc-a", 500); replacedItemCount != 1 {
		test.Fatalf("detail must replace items: %d", replacedItemCount)
	}
	if err := db.QueryRowContext(ctx, "SELECT descricao FROM invoice_items WHERE account_id = 'acc-a' AND invoice_id = 500 AND item_id = 9").Scan(&itemDesc); err != nil || itemDesc != "Only" {
		test.Fatalf("replaced item: %v %v", itemDesc, err)
	}
	if clearedInstallmentCount := invoiceChildCount(test, db, "invoice_installments", "acc-a", 500); clearedInstallmentCount != 0 {
		test.Fatalf("empty parcelas must clear installments: %d", clearedInstallmentCount)
	}
	if clearedMarkerCount := invoiceChildCount(test, db, "invoice_markers", "acc-a", 500); clearedMarkerCount != 0 {
		test.Fatalf("missing marcadores must clear markers: %d", clearedMarkerCount)
	}
	got = invoiceQueryRow(test, db, "acc-a", 500)
	if got["numero"] != "123" || got["observacoes"] != "obs" {
		test.Fatalf("unmapped columns keep stored values: %v", got)
	}

	// A later list write changes list_seen_at and upserts list items without changing detail_state.
	if _, err := WriteInvoiceList(ctx, db, "acc-a", list, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	got = invoiceQueryRow(test, db, "acc-a", 500)
	if got["detail_state"] != "detail" {
		test.Fatalf("list must not change detail_state: %v", got["detail_state"])
	}
	if got["observacoes"] != "obs" {
		test.Fatalf("list must not NULL detail fields: %v", got["observacoes"])
	}
	if got["list_seen_at"] != "2026-09-16T09:00:00-03:00" {
		test.Fatalf("list_seen_at: %v", got["list_seen_at"])
	}
	if finalItemCount := invoiceChildCount(test, db, "invoice_items", "acc-a", 500); finalItemCount != 1 {
		test.Fatalf("list item upsert: %d", finalItemCount)
	}
	fkClean(test, db)
}

func TestInvoiceMissingParentStub(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	detail := json.RawMessage(`{
		"id": 501, "tipo": "E", "situacao": "2",
		"cliente": {"id": 601}, "vendedor": {"id": 62},
		"idFormaEnvio": 73, "idFormaFrete": 74,
		"idFormaPagamento": 75, "idMeioPagamento": 76,
		"idIntermediador": 77, "idNaturezaOperacao": 78,
		"ecommerce": {"id": 82},
		"origem": {"id": "42", "tipo": "pedido_compra"}
	}`)
	if _, err := WriteInvoiceDetail(ctx, db, "acc-a", detail, testNow); err != nil {
		test.Fatal(err)
	}
	for _, tc := range []struct {
		table string
		id    int64
	}{
		{"contacts", 601}, {"sellers", 62}, {"shipping_methods", 73},
		{"freight_methods", 74}, {"payment_methods", 75}, {"payment_means", 76},
		{"intermediaries", 77}, {"operation_natures", 78}, {"sales_channels", 82},
	} {
		var stub int
		if err := db.QueryRowContext(ctx, "SELECT is_stub FROM "+tc.table+" WHERE account_id = 'acc-a' AND id = ?", tc.id).Scan(&stub); err != nil || stub != 1 {
			test.Fatalf("stub %s/%d: %v %v", tc.table, tc.id, stub, err)
		}
	}
	got := invoiceQueryRow(test, db, "acc-a", 501)
	if got["origem_tipo"] != "pedido_compra" || got["origem_id"] != "42" {
		test.Fatalf("origem stored as received: %v", got)
	}
	fkClean(test, db)
}

func TestInvoiceCrossAccount(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	if _, err := db.ExecContext(ctx, "INSERT INTO invoices(account_id, id) VALUES('acc-a', 502)"); err != nil {
		test.Fatal(err)
	}
	// A raw child in acc-b pointing at the acc-a invoice is rejected by
	// the composite foreign key.
	if _, err := db.ExecContext(ctx, "INSERT INTO invoice_items(account_id, invoice_id, item_id) VALUES('acc-b', 502, 1)"); err == nil {
		test.Fatal("cross-account invoice item should have been rejected")
	}
	// A writer reference to an id that exists only in acc-b gets a
	// same-account stub, never a reference into acc-b.
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id) VALUES('acc-b', 602)"); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteInvoiceDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 503, "cliente": {"id": 602}}`), testNow); err != nil {
		test.Fatal(err)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 602").Scan(&stub); err != nil || stub != 1 {
		test.Fatalf("same-account stub: %v %v", stub, err)
	}
	fkClean(test, db)
}

func TestInvoiceInvalidEnum(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"id": 504, "tipo": "X"}`),
		json.RawMessage(`{"id": 504, "situacao": "99"}`),
		json.RawMessage(`{"id": 504, "origem": {"tipo": "bogus"}}`),
		json.RawMessage(`{"id": 504, "finalidade": 42}`),
		json.RawMessage(`{"id": 504, "regimeTributario": 9}`),
		json.RawMessage(`{"id": 504, "itens": [{"idItem": 1, "tipo": "X"}]}`),
	} {
		if _, err := WriteInvoiceDetail(ctx, db, "acc-a", raw, testNow); err == nil {
			test.Fatalf("invalid enum must fail: %s", raw)
		}
	}
	if _, err := WriteInvoiceList(ctx, db, "acc-a", json.RawMessage(`{"id": 505, "tipo": "Z"}`), testNow); err == nil {
		test.Fatal("invalid list enum must fail")
	}
	if rejectedCount := count(test, db, "SELECT count(*) FROM invoices WHERE account_id = 'acc-a' AND id IN (504, 505)"); rejectedCount != 0 {
		test.Fatalf("rejected write must store nothing: %d", rejectedCount)
	}
	fkClean(test, db)
}

func TestInvoiceBadMoney(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	res, err := WriteInvoiceDetail(ctx, db, "acc-a", json.RawMessage(`{
		"id": 506, "tipo": "S", "situacao": "1",
		"valor": "abc", "valorProdutos": -5, "valorNotaComImpostos": 10.005,
		"itens": [{"idItem": 1, "valorTotal": "nope"}],
		"parcelas": [{"valor": -1}]
	}`), testNow)
	if err != nil {
		test.Fatal(err)
	}
	if !has(res.Skipped, "valor") || !has(res.Skipped, "valorProdutos") || !has(res.Skipped, "itens.valorTotal") || !has(res.Skipped, "parcelas.valor") {
		test.Fatalf("bad money must be counted: %v", res.Skipped)
	}
	got := invoiceQueryRow(test, db, "acc-a", 506)
	if got["valor_cents"] != nil {
		test.Fatalf("bad money must be NULL, never 0: %v", got["valor_cents"])
	}
	if got["valor_nota_com_impostos_cents"] != int64(1001) {
		test.Fatalf("money rounding: %v", got["valor_nota_com_impostos_cents"])
	}
	var itemTotal any
	if err := db.QueryRowContext(ctx, "SELECT valor_total_cents FROM invoice_items WHERE account_id = 'acc-a' AND invoice_id = 506 AND item_id = 1").Scan(&itemTotal); err != nil {
		test.Fatal(err)
	}
	if itemTotal != nil {
		test.Fatalf("bad item money must be NULL: %v", itemTotal)
	}
	fkClean(test, db)
}
func TestInvoiceSnapshotNullAndListItems(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	detail := json.RawMessage(`{"id":42,"cliente":{"id":9,"nome":"Snapshot","codigo":"C","endereco":{"endereco":"Rua","numero":"12"}},"vendedor":{"id":8,"nome":"V"},"transportador":{"nome":"Carrier"},"itens":[{"idItem":3,"descricao":"Detail","quantidade":2}]}`)
	if _, err := WriteInvoiceDetail(ctx, db, "acc-a", detail, testNow); err != nil {
		t.Fatal(err)
	}
	list := json.RawMessage(`{"id":42,"cliente":{"nome":null,"endereco":{"numero":null}},"vendedor":{"nome":null},"itens":[{"idItem":3,"codigo":"A","valorTotal":12.5,"quantidade":null},{"idItem":4,"descricao":"List item"}]}`)
	if _, err := WriteInvoiceList(ctx, db, "acc-a", list, testNow); err != nil {
		t.Fatal(err)
	}
	var name, code, street, number, seller, carrier sql.NullString
	var clientID, sellerID int64
	if err := db.QueryRowContext(ctx, `SELECT cliente_id, vendedor_id, cliente_nome, cliente_codigo, cliente_endereco_endereco, cliente_endereco_numero, vendedor_nome, transportador_nome FROM invoices WHERE account_id=? AND id=?`, "acc-a", 42).Scan(&clientID, &sellerID, &name, &code, &street, &number, &seller, &carrier); err != nil {
		t.Fatal(err)
	}
	if clientID != 9 || sellerID != 8 || name.Valid || number.Valid || seller.Valid || code.String != "C" || street.String != "Rua" || carrier.String != "Carrier" {
		t.Fatalf("unexpected snapshot: %d %d %v %v %v %v %v %v", clientID, sellerID, name, code, street, number, seller, carrier)
	}
	var desc sql.NullString
	var cents int64
	if err := db.QueryRowContext(ctx, `SELECT descricao, valor_total_cents FROM invoice_items WHERE account_id=? AND invoice_id=? AND item_id=?`, "acc-a", 42, 3).Scan(&desc, &cents); err != nil {
		t.Fatal(err)
	}
	if desc.Valid || cents != 1250 {
		t.Fatalf("item %v %d", desc, cents)
	}
	var quantity sql.NullFloat64
	if err := db.QueryRowContext(ctx, `SELECT quantidade FROM invoice_items WHERE account_id=? AND invoice_id=? AND item_id=?`, "acc-a", 42, 3).Scan(&quantity); err != nil || quantity.Valid {
		t.Fatalf("item quantity: %v %v", quantity, err)
	}
	if count(t, db, `SELECT count(*) FROM invoice_items WHERE account_id=? AND invoice_id=?`, "acc-a", 42) != 2 {
		t.Fatal("list items missing")
	}
	var contactName sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT nome FROM contacts WHERE account_id=? AND id=?`, "acc-a", 9).Scan(&contactName); err != nil || contactName.Valid {
		t.Fatalf("snapshot merged into contact: %v %v", contactName, err)
	}
}
func TestInvoiceItemsNullableIDAndAtomicReplace(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	initial := json.RawMessage(`{"id":77,"itens":[{"idItem":null,"descricao":"sem id"},{"idItem":5,"descricao":"original"}]}`)
	if _, err := WriteInvoiceList(ctx, db, "acc-a", initial, testNow); err != nil {
		t.Fatal(err)
	}
	var id sql.NullInt64
	var description string
	if err := db.QueryRowContext(ctx, `SELECT item_id, descricao FROM invoice_items WHERE account_id=? AND invoice_id=? AND position=0`, "acc-a", 77).Scan(&id, &description); err != nil || id.Valid || description != "sem id" {
		t.Fatalf("nullable item: %v %q %v", id, description, err)
	}
	duplicate := json.RawMessage(`{"id":77,"numero":"changed","itens":[{"idItem":5},{"idItem":5}]}`)
	if _, err := WriteInvoiceList(ctx, db, "acc-a", duplicate, testNextDayNow); err == nil {
		t.Fatal("duplicate item ID accepted")
	}
	if count(t, db, `SELECT count(*) FROM invoice_items WHERE account_id=? AND invoice_id=?`, "acc-a", 77) != 2 {
		t.Fatal("failed replacement was not rolled back")
	}
	if err := db.QueryRowContext(ctx, `SELECT descricao FROM invoice_items WHERE account_id=? AND invoice_id=? AND position=0`, "acc-a", 77).Scan(&description); err != nil || description != "sem id" {
		t.Fatalf("rollback lost original item: %q %v", description, err)
	}
	if _, err := WriteInvoiceList(ctx, db, "acc-a", json.RawMessage(`{"id":77,"itens":[{"descricao":"replacement"}]}`), testNextDayNow); err != nil {
		t.Fatal(err)
	}
	if count(t, db, `SELECT count(*) FROM invoice_items WHERE account_id=? AND invoice_id=?`, "acc-a", 77) != 1 {
		t.Fatal("stale item survived replacement")
	}
}
