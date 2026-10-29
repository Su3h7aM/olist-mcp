package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

func payableQueryRow(test *testing.T, db *sql.DB, account string, id int64) map[string]any {
	test.Helper()
	cols := []string{"situacao", "data", "data_vencimento", "data_competencia", "data_liquidacao", "historico", "numero_documento", "valor_cents", "saldo_cents", "juros_cents", "multa_cents", "valor_pago_cents", "dia_vencimento", "dia_semana_vencimento", "ocorrencia", "quantidade_parcelas", "contato_id", "categoria_id", "forma_pagamento_id", "detail_state", "is_stub", "list_seen_at", "detail_synced_at"}
	query := "SELECT situacao, data, data_vencimento, data_competencia, data_liquidacao, historico, numero_documento, valor_cents, saldo_cents, juros_cents, multa_cents, valor_pago_cents, dia_vencimento, dia_semana_vencimento, ocorrencia, quantidade_parcelas, contato_id, categoria_id, forma_pagamento_id, detail_state, is_stub, list_seen_at, detail_synced_at FROM payables WHERE account_id = ? AND id = ?"
	row := db.QueryRowContext(context.Background(), query, account, id)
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

func TestPayableListThenDetail(test2 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test2)
	list := json.RawMessage(`{"id": 700, "situacao": "aberto", "data": "2024-01-02", "dataVencimento": "2024-02-02", "historico": "Compra", "valor": 100.5, "saldo": 100.5, "numeroDocumento": "NF1", "serieDocumento": "1", "cliente": {"id": 701, "nome": "Fornecedor"}, "zzz": "drift"}`)
	res, err := WritePayableList(ctx, db, "acc-a", list, testNow)
	if err != nil {
		test2.Fatal(err)
	}
	if !has(res.Skipped, "zzz") {
		test2.Fatalf("drift not reported: %v", res.Skipped)
	}
	got := payableQueryRow(test2, db, "acc-a", 700)
	if got["situacao"] != "aberto" || got["valor_cents"] != int64(10050) || got["saldo_cents"] != int64(10050) || got["contato_id"] != int64(701) || got["detail_state"] != "list" || got["list_seen_at"] == nil || got["detail_synced_at"] != nil {
		test2.Fatalf("list row: %v", got)
	}
	if got["data"] != "2024-01-02" || got["data_vencimento"] != "2024-02-02" {
		test2.Fatalf("list dates: %v", got)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 701").Scan(&stub); err != nil || stub != 1 {
		test2.Fatalf("missing contact stub: %v %v", stub, err)
	}
	detail := json.RawMessage(`{"id": 700, "situacao": "parcial", "data": "2024-01-02", "dataVencimento": "2024-02-02", "dataCompetencia": "2024-01-01", "dataLiquidacao": "2024-01-20", "diaVencimento": 5, "diaSemanaVencimento": 3, "numeroDocumento": "NF1", "ocorrencia": "M", "quantidadeParcelas": 3, "valor": 12.345, "saldo": 2.5, "valorPago": 10, "multa": 1.25, "juros": 0.1, "contato": {"id": 701}, "categoria": {"id": 702}, "formaPagamento": {"id": 703}, "historico": "Compra"}`)
	receipts := []json.RawMessage{
		json.RawMessage(`{"id": 1, "data": "2024-01-20", "idConta": "C9", "valorPago": 10, "valorTaxa": 0.5, "valorJuro": 0.1, "valorDesconto": 0, "valorAcrescimo": 0.2, "tipo": 1}`),
		json.RawMessage(`{"id": 2, "data": "2024-01-21", "valorPago": 1}`),
	}
	markers := []json.RawMessage{json.RawMessage(`{"descricao": "urgente"}`)}
	if _, err := WritePayableDetail(ctx, db, "acc-a", detail, receipts, markers, testNow); err != nil {
		test2.Fatal(err)
	}
	got = payableQueryRow(test2, db, "acc-a", 700)
	if got["detail_state"] != "detail" || got["valor_cents"] != int64(1235) || got["valor_pago_cents"] != int64(1000) || got["multa_cents"] != int64(125) || got["juros_cents"] != int64(10) || got["saldo_cents"] != int64(250) {
		test2.Fatalf("detail money: %v", got)
	}
	if got["ocorrencia"] != "M" || got["dia_vencimento"] != int64(5) || got["dia_semana_vencimento"] != int64(3) || got["quantidade_parcelas"] != int64(3) || got["categoria_id"] != int64(702) || got["forma_pagamento_id"] != int64(703) || got["data_competencia"] != "2024-01-01" || got["data_liquidacao"] != "2024-01-20" {
		test2.Fatalf("detail fields: %v", got)
	}
	if count(test2, db, "SELECT count(*) FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 700") != 2 {
		test2.Fatal("receipts not written")
	}
	if count(test2, db, "SELECT count(*) FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 700 AND receipt_id = 1 AND valor_pago_cents = 1000 AND valor_taxa_cents = 50 AND id_conta = 'C9' AND tipo = 1") != 1 {
		test2.Fatal("receipt row wrong")
	}
	if count(test2, db, "SELECT count(*) FROM payable_markers WHERE account_id = 'acc-a' AND payable_id = 700 AND position = 0 AND descricao = 'urgente'") != 1 {
		test2.Fatal("markers not written")
	}
	if count(test2, db, "SELECT count(*) FROM revenue_expense_categories WHERE account_id = 'acc-a' AND id = 702 AND is_stub = 1") != 1 {
		test2.Fatal("missing categoria stub")
	}
	if count(test2, db, "SELECT count(*) FROM payment_methods WHERE account_id = 'acc-a' AND id = 703 AND is_stub = 1") != 1 {
		test2.Fatal("missing forma stub")
	}
	if _, err := WritePayableList(ctx, db, "acc-a", list, testNow2); err != nil {
		test2.Fatal(err)
	}
	got = payableQueryRow(test2, db, "acc-a", 700)
	if got["detail_state"] != "detail" || got["valor_pago_cents"] != int64(1000) || got["categoria_id"] != int64(702) {
		test2.Fatalf("list destroyed detail: %v", got)
	}
	if count(test2, db, "SELECT count(*) FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 700") != 2 || count(test2, db, "SELECT count(*) FROM payable_markers WHERE account_id = 'acc-a' AND payable_id = 700") != 1 {
		test2.Fatal("list touched children")
	}
	fkClean(test2, db)
}

func TestPayableChildrenReplace(test3 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test3)
	detail := json.RawMessage(`{"id": 710, "situacao": "aberto", "valor": 5, "saldo": 5, "juros": 0, "multa": 0, "valorPago": 0}`)
	first := []json.RawMessage{json.RawMessage(`{"id": 1, "valorPago": 1, "valorTaxa": 0, "valorJuro": 0, "valorDesconto": 0, "valorAcrescimo": 0}`)}
	if _, err := WritePayableDetail(ctx, db, "acc-a", detail, first, []json.RawMessage{json.RawMessage(`{"descricao": "a"}`), json.RawMessage(`{"descricao": "b"}`)}, testNow); err != nil {
		test3.Fatal(err)
	}
	second := []json.RawMessage{json.RawMessage(`{"id": 2, "valorPago": 2, "valorTaxa": 0, "valorJuro": 0, "valorDesconto": 0, "valorAcrescimo": 0}`)}
	if _, err := WritePayableReceipts(ctx, db, "acc-a", 710, second, testNow2); err != nil {
		test3.Fatal(err)
	}
	if count(test3, db, "SELECT count(*) FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 710 AND receipt_id = 2 AND valor_pago_cents = 200") != 1 || count(test3, db, "SELECT count(*) FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 710") != 1 {
		test3.Fatal("receipts not replaced")
	}
	if _, err := WritePayableMarkers(ctx, db, "acc-a", 710, nil, testNow2); err != nil {
		test3.Fatal(err)
	}
	if count(test3, db, "SELECT count(*) FROM payable_markers WHERE account_id = 'acc-a' AND payable_id = 710") != 0 {
		test3.Fatal("markers not replaced")
	}
	if _, err := WritePayableDetail(ctx, db, "acc-a", detail, []json.RawMessage{}, nil, testNow2); err != nil {
		test3.Fatal(err)
	}
	if count(test3, db, "SELECT count(*) FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 710") != 0 {
		test3.Fatal("detail did not replace receipts")
	}
	fkClean(test3, db)
}

func TestPayableCrossAccount(test4 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test4)
	if _, err := db.ExecContext(ctx, "INSERT INTO payables(account_id, id) VALUES('acc-a', 720)"); err != nil {
		test4.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO payable_receipts(account_id, payable_id, receipt_id) VALUES('acc-b', 720, 1)"); err == nil {
		test4.Fatal("cross-account receipt accepted")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO payable_markers(account_id, payable_id, position) VALUES('acc-b', 720, 0)"); err == nil {
		test4.Fatal("cross-account marker accepted")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id) VALUES('acc-b', 721)"); err != nil {
		test4.Fatal(err)
	}
	if _, err := WritePayableDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 722, "situacao": "aberto", "contato": {"id": 721}, "valor": 1, "saldo": 1, "juros": 0, "multa": 0, "valorPago": 0}`), nil, nil, testNow); err != nil {
		test4.Fatal(err)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 721").Scan(&stub); err != nil || stub != 1 {
		test4.Fatalf("same-account stub: %v %v", stub, err)
	}
	fkClean(test4, db)
}

func TestPayableInvalidEnum(test5 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test5)
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"id": 730, "situacao": "bogus"}`),
		json.RawMessage(`{"id": 730, "situacao": "aberto", "ocorrencia": "X", "valor": 1, "saldo": 1, "juros": 0, "multa": 0, "valorPago": 0}`),
		json.RawMessage(`{"id": 730, "situacao": "aberto", "diaSemanaVencimento": 9, "valor": 1, "saldo": 1, "juros": 0, "multa": 0, "valorPago": 0}`),
	} {
		if _, err := WritePayableDetail(ctx, db, "acc-a", raw, nil, nil, testNow); err == nil {
			test5.Fatalf("invalid enum must fail: %s", raw)
		}
	}
	if _, err := WritePayableList(ctx, db, "acc-a", json.RawMessage(`{"id": 731, "situacao": "bogus"}`), testNow); err == nil {
		test5.Fatal("invalid list enum must fail")
	}
	if sELECTCountFROMPayablesWHEREAccountIdAccAANDIdIN730731 := count(test5, db, "SELECT count(*) FROM payables WHERE account_id = 'acc-a' AND id IN (730, 731)"); sELECTCountFROMPayablesWHEREAccountIdAccAANDIdIN730731 != 0 {
		test5.Fatalf("rejected write must store nothing: %d", sELECTCountFROMPayablesWHEREAccountIdAccAANDIdIN730731)
	}
	fkClean(test5, db)
}

func TestPayableBadMoney(test6 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test6)
	res, err := WritePayableDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 740, "situacao": "aberto", "valor": "abc", "saldo": -5, "juros": 10.005, "multa": 0, "valorPago": 0}`), []json.RawMessage{json.RawMessage(`{"id": 1, "valorPago": "nope", "valorTaxa": 0, "valorJuro": 0, "valorDesconto": 0, "valorAcrescimo": 0}`)}, nil, testNow)
	if err != nil {
		test6.Fatal(err)
	}
	if !has(res.Skipped, "valor") || !has(res.Skipped, "saldo") || !has(res.Skipped, "recebimentos.valorPago") {
		test6.Fatalf("bad money must be counted: %v", res.Skipped)
	}
	got := payableQueryRow(test6, db, "acc-a", 740)
	if got["valor_cents"] != nil || got["saldo_cents"] != nil {
		test6.Fatalf("bad money must be NULL, never 0: %v", got)
	}
	if got["juros_cents"] != int64(1001) {
		test6.Fatalf("money rounding: %v", got["juros_cents"])
	}
	var receiptTotal any
	if err := db.QueryRowContext(ctx, "SELECT valor_pago_cents FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 740 AND receipt_id = 1").Scan(&receiptTotal); err != nil {
		test6.Fatal(err)
	}
	if receiptTotal != nil {
		test6.Fatalf("bad receipt money must be NULL: %v", receiptTotal)
	}
	fkClean(test6, db)
}
func TestPayableDetailKeepsChildrenWhenNotFetched(test *testing.T) {
	contextValue := context.Background()
	database := openTestDB(test)
	detail := json.RawMessage(`{"id": 990}`)
	receipts := []json.RawMessage{json.RawMessage(`{"id": 1}`)}
	markers := []json.RawMessage{json.RawMessage(`{"descricao": "marker"}`)}
	if _, err := WritePayableDetail(contextValue, database, "acc-a", detail, receipts, markers, testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WritePayableDetail(contextValue, database, "acc-a", detail, nil, nil, testNow2); err != nil {
		test.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 990 AND receipt_id = 1", "SELECT count(*) FROM payable_markers WHERE account_id = 'acc-a' AND payable_id = 990 AND descricao = 'marker'"} {
		var actual int
		if err := database.QueryRowContext(contextValue, query).Scan(&actual); err != nil {
			test.Fatal(err)
		}
		if actual != 1 {
			test.Errorf("%s: got %d rows, want 1", query, actual)
		}
	}
}
func TestPayableDetailEmptySliceClearsChildren(test *testing.T) {
	contextValue := context.Background()
	database := openTestDB(test)
	detail := json.RawMessage(`{"id": 990}`)
	receipts := []json.RawMessage{json.RawMessage(`{"id": 1}`)}
	markers := []json.RawMessage{json.RawMessage(`{"descricao": "marker"}`)}
	if _, err := WritePayableDetail(contextValue, database, "acc-a", detail, receipts, markers, testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WritePayableDetail(contextValue, database, "acc-a", detail, []json.RawMessage{}, []json.RawMessage{}, testNow2); err != nil {
		test.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM payable_receipts WHERE account_id = 'acc-a' AND payable_id = 990 AND receipt_id = 1", "SELECT count(*) FROM payable_markers WHERE account_id = 'acc-a' AND payable_id = 990 AND descricao = 'marker'"} {
		var actual int
		if err := database.QueryRowContext(contextValue, query).Scan(&actual); err != nil {
			test.Fatal(err)
		}
		if actual != 0 {
			test.Errorf("%s: got %d rows, want 0", query, actual)
		}
	}
}
