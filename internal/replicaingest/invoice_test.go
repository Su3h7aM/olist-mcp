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

func invoiceChildCount(test2 *testing.T, db *sql.DB, table string, account string, id int64) int {
	test2.Helper()
	return count(test2, db, "SELECT count(*) FROM "+table+" WHERE account_id = ? AND invoice_id = ?", account, id)
}

func TestInvoiceListThenDetail(test3 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test3)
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
		test3.Fatal(err)
	}
	if !has(res.Skipped, "zzz") || !has(res.Skipped, "origem.bogus") || !has(res.Skipped, "cliente.email") || !has(res.Skipped, "vendedor.nome") || !has(res.Skipped, "ecommerce.nome") {
		test3.Fatalf("drift not reported: %v", res.Skipped)
	}
	got := invoiceQueryRow(test3, db, "acc-a", 500)
	if got["numero"] != "123" || got["tipo"] != "S" || got["situacao"] != "1" {
		test3.Fatalf("list row: %v", got)
	}
	if got["detail_state"] != "list" {
		test3.Fatalf("list write must leave detail_state=list: %v", got["detail_state"])
	}
	if got["finalidade"] != nil || got["observacoes"] != nil || got["valor_nota_com_impostos_cents"] != nil {
		test3.Fatalf("detail-only columns must be NULL after list: %v", got)
	}
	if got["origem_tipo"] != "venda" || got["origem_id"] != "900" {
		test3.Fatalf("origem: %v", got)
	}
	if got["valor_cents"] != int64(10050) {
		test3.Fatalf("valor rounding: %v", got["valor_cents"])
	}
	if got["list_seen_at"] != "2026-09-15T12:00:00Z" {
		test3.Fatalf("list_seen_at: %v", got["list_seen_at"])
	}
	if accA := invoiceChildCount(test3, db, "invoice_items", "acc-a", 500); accA != 0 {
		test3.Fatalf("list write must not write children: %d", accA)
	}
	// A missing cliente creates a same-account stub.
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 600").Scan(&stub); err != nil || stub != 1 {
		test3.Fatalf("cliente stub: %v %v", stub, err)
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
	if _, err := WriteInvoiceDetail(ctx, db, "acc-a", detail, testNow2); err != nil {
		test3.Fatal(err)
	}
	got = invoiceQueryRow(test3, db, "acc-a", 500)
	if got["situacao"] != "6" || got["finalidade"] != "1" {
		test3.Fatalf("numeric codes stored as text: %v", got)
	}
	if got["observacoes"] != "obs" || got["valor_nota_com_impostos_cents"] != int64(12075) {
		test3.Fatalf("detail fields: %v", got)
	}
	if got["numero"] != "123" || got["ecommerce_numero_pedido_ecommerce"] != "E1" {
		test3.Fatalf("list fields kept: %v", got)
	}
	if got["detail_state"] != "detail" || got["detail_synced_at"] != "2026-09-16T12:00:00Z" {
		test3.Fatalf("detail state: %v", got)
	}
	if accACount := invoiceChildCount(test3, db, "invoice_items", "acc-a", 500); accACount != 2 {
		test3.Fatalf("items: %d", accACount)
	}
	if count4 := invoiceChildCount(test3, db, "invoice_installments", "acc-a", 500); count4 != 2 {
		test3.Fatalf("installments: %d", count4)
	}
	if count5 := invoiceChildCount(test3, db, "invoice_integrated_payments", "acc-a", 500); count5 != 1 {
		test3.Fatalf("integrated payments: %d", count5)
	}
	if count6 := invoiceChildCount(test3, db, "invoice_markers", "acc-a", 500); count6 != 1 {
		test3.Fatalf("markers: %d", count6)
	}
	var itemDesc, itemTipo string
	var icmsCents int64
	var cbsCents int64
	if err := db.QueryRowContext(ctx, "SELECT descricao, tipo, icms_valor_imposto_cents, ibscbsis_valor_cbs_cents FROM invoice_items WHERE account_id = 'acc-a' AND invoice_id = 500 AND item_id = 1").Scan(&itemDesc, &itemTipo, &icmsCents, &cbsCents); err != nil {
		test3.Fatal(err)
	}
	if itemDesc != "Widget" || itemTipo != "P" || icmsCents != 440 || cbsCents != 660 {
		test3.Fatalf("item tax: %q %q %d %d", itemDesc, itemTipo, icmsCents, cbsCents)
	}
	var instRef string
	var instCents int64
	if err := db.QueryRowContext(ctx, "SELECT forma_pagamento_ref, valor_cents FROM invoice_installments WHERE account_id = 'acc-a' AND invoice_id = 500 AND position = 0").Scan(&instRef, &instCents); err != nil {
		test3.Fatal(err)
	}
	if instRef != "FP" || instCents != 6025 {
		test3.Fatalf("installment: %q %d", instRef, instCents)
	}
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 700").Scan(&stub); err != nil || stub != 1 {
		test3.Fatalf("product stub: %v %v", stub, err)
	}
	fkClean(test3, db)

	// A second detail replaces children instead of appending.
	detail2 := json.RawMessage(`{"id": 500, "itens": [{"idItem": 9, "descricao": "Only"}], "parcelas": []}`)
	if _, err := WriteInvoiceDetail(ctx, db, "acc-a", detail2, testNow2); err != nil {
		test3.Fatal(err)
	}
	if count7 := invoiceChildCount(test3, db, "invoice_items", "acc-a", 500); count7 != 1 {
		test3.Fatalf("detail must replace items: %d", count7)
	}
	if err := db.QueryRowContext(ctx, "SELECT descricao FROM invoice_items WHERE account_id = 'acc-a' AND invoice_id = 500 AND item_id = 9").Scan(&itemDesc); err != nil || itemDesc != "Only" {
		test3.Fatalf("replaced item: %v %v", itemDesc, err)
	}
	if count8 := invoiceChildCount(test3, db, "invoice_installments", "acc-a", 500); count8 != 0 {
		test3.Fatalf("empty parcelas must clear installments: %d", count8)
	}
	if count9 := invoiceChildCount(test3, db, "invoice_markers", "acc-a", 500); count9 != 0 {
		test3.Fatalf("missing marcadores must clear markers: %d", count9)
	}
	got = invoiceQueryRow(test3, db, "acc-a", 500)
	if got["numero"] != "123" || got["observacoes"] != "obs" {
		test3.Fatalf("unmapped columns keep stored values: %v", got)
	}

	// A later list write changes list_seen_at but not detail_state or children.
	if _, err := WriteInvoiceList(ctx, db, "acc-a", list, testNow2); err != nil {
		test3.Fatal(err)
	}
	got = invoiceQueryRow(test3, db, "acc-a", 500)
	if got["detail_state"] != "detail" {
		test3.Fatalf("list must not change detail_state: %v", got["detail_state"])
	}
	if got["observacoes"] != "obs" {
		test3.Fatalf("list must not NULL detail fields: %v", got["observacoes"])
	}
	if got["list_seen_at"] != "2026-09-16T12:00:00Z" {
		test3.Fatalf("list_seen_at: %v", got["list_seen_at"])
	}
	if count10 := invoiceChildCount(test3, db, "invoice_items", "acc-a", 500); count10 != 1 {
		test3.Fatalf("list must not touch children: %d", count10)
	}
	fkClean(test3, db)
}

func TestInvoiceMissingParentStub(test4 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test4)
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
		test4.Fatal(err)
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
			test4.Fatalf("stub %s/%d: %v %v", tc.table, tc.id, stub, err)
		}
	}
	got := invoiceQueryRow(test4, db, "acc-a", 501)
	if got["origem_tipo"] != "pedido_compra" || got["origem_id"] != "42" {
		test4.Fatalf("origem stored as received: %v", got)
	}
	fkClean(test4, db)
}

func TestInvoiceCrossAccount(test5 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test5)
	if _, err := db.ExecContext(ctx, "INSERT INTO invoices(account_id, id) VALUES('acc-a', 502)"); err != nil {
		test5.Fatal(err)
	}
	// A raw child in acc-b pointing at the acc-a invoice is rejected by
	// the composite foreign key.
	if _, err := db.ExecContext(ctx, "INSERT INTO invoice_items(account_id, invoice_id, item_id) VALUES('acc-b', 502, 1)"); err == nil {
		test5.Fatal("cross-account invoice item should have been rejected")
	}
	// A writer reference to an id that exists only in acc-b gets a
	// same-account stub, never a reference into acc-b.
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id) VALUES('acc-b', 602)"); err != nil {
		test5.Fatal(err)
	}
	if _, err := WriteInvoiceDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 503, "cliente": {"id": 602}}`), testNow); err != nil {
		test5.Fatal(err)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 602").Scan(&stub); err != nil || stub != 1 {
		test5.Fatalf("same-account stub: %v %v", stub, err)
	}
	fkClean(test5, db)
}

func TestInvoiceInvalidEnum(test6 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test6)
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"id": 504, "tipo": "X"}`),
		json.RawMessage(`{"id": 504, "situacao": "99"}`),
		json.RawMessage(`{"id": 504, "origem": {"tipo": "bogus"}}`),
		json.RawMessage(`{"id": 504, "finalidade": 42}`),
		json.RawMessage(`{"id": 504, "regimeTributario": 9}`),
		json.RawMessage(`{"id": 504, "itens": [{"idItem": 1, "tipo": "X"}]}`),
	} {
		if _, err := WriteInvoiceDetail(ctx, db, "acc-a", raw, testNow); err == nil {
			test6.Fatalf("invalid enum must fail: %s", raw)
		}
	}
	if _, err := WriteInvoiceList(ctx, db, "acc-a", json.RawMessage(`{"id": 505, "tipo": "Z"}`), testNow); err == nil {
		test6.Fatal("invalid list enum must fail")
	}
	if sELECTCountFROMInvoicesWHEREAccountIdAccAANDIdIN504505 := count(test6, db, "SELECT count(*) FROM invoices WHERE account_id = 'acc-a' AND id IN (504, 505)"); sELECTCountFROMInvoicesWHEREAccountIdAccAANDIdIN504505 != 0 {
		test6.Fatalf("rejected write must store nothing: %d", sELECTCountFROMInvoicesWHEREAccountIdAccAANDIdIN504505)
	}
	fkClean(test6, db)
}

func TestInvoiceBadMoney(test7 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test7)
	res, err := WriteInvoiceDetail(ctx, db, "acc-a", json.RawMessage(`{
		"id": 506, "tipo": "S", "situacao": "1",
		"valor": "abc", "valorProdutos": -5, "valorNotaComImpostos": 10.005,
		"itens": [{"idItem": 1, "valorTotal": "nope"}],
		"parcelas": [{"valor": -1}]
	}`), testNow)
	if err != nil {
		test7.Fatal(err)
	}
	if !has(res.Skipped, "valor") || !has(res.Skipped, "valorProdutos") || !has(res.Skipped, "itens.valorTotal") || !has(res.Skipped, "parcelas.valor") {
		test7.Fatalf("bad money must be counted: %v", res.Skipped)
	}
	got := invoiceQueryRow(test7, db, "acc-a", 506)
	if got["valor_cents"] != nil {
		test7.Fatalf("bad money must be NULL, never 0: %v", got["valor_cents"])
	}
	if got["valor_nota_com_impostos_cents"] != int64(1001) {
		test7.Fatalf("money rounding: %v", got["valor_nota_com_impostos_cents"])
	}
	var itemTotal any
	if err := db.QueryRowContext(ctx, "SELECT valor_total_cents FROM invoice_items WHERE account_id = 'acc-a' AND invoice_id = 506 AND item_id = 1").Scan(&itemTotal); err != nil {
		test7.Fatal(err)
	}
	if itemTotal != nil {
		test7.Fatalf("bad item money must be NULL: %v", itemTotal)
	}
	fkClean(test7, db)
}
