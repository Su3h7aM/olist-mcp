package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
)

func receivableQueryRow(test *testing.T, db *sql.DB, account string, id int64) map[string]any {
	test.Helper()
	cols := []string{"situacao", "data", "data_vencimento", "data_atualizacao", "data_competencia", "data_liquidacao", "historico", "numero_documento", "numero_banco", "valor_cents", "saldo_cents", "juros_cents", "multa_cents", "valor_pago_cents", "taxa_cents", "dia_vencimento", "dia_semana_vencimento", "ocorrencia", "quantidade_parcelas", "quantidade_parcelas_antecipadas", "link_boleto", "contato_id", "categoria_id", "forma_recebimento_id", "detail_state", "is_stub", "list_seen_at", "detail_synced_at"}
	query := "SELECT situacao, data, data_vencimento, data_atualizacao, data_competencia, data_liquidacao, historico, numero_documento, numero_banco, valor_cents, saldo_cents, juros_cents, multa_cents, valor_pago_cents, taxa_cents, dia_vencimento, dia_semana_vencimento, ocorrencia, quantidade_parcelas, quantidade_parcelas_antecipadas, link_boleto, contato_id, categoria_id, forma_recebimento_id, detail_state, is_stub, list_seen_at, detail_synced_at FROM receivables WHERE account_id = ? AND id = ?"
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

func TestReceivableListThenDetail(test2 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test2)
	list := json.RawMessage(`{"id": 800, "situacao": "aberto", "data": "2024-01-02", "dataVencimento": "2024-02-02", "dataAtualizacao": "2024-01-03", "historico": "Venda", "valor": 200.75, "saldo": 200.75, "numeroDocumento": "NF2", "numeroBanco": "B1", "serieDocumento": "1", "quantidadeParcelasAntecipadas": 1, "cliente": {"id": 801, "nome": "Cliente"}, "zzz": "drift"}`)
	res, err := WriteReceivableList(ctx, db, "acc-a", list, testNow)
	if err != nil {
		test2.Fatal(err)
	}
	if !has(res.Skipped, "zzz") {
		test2.Fatalf("drift not reported: %v", res.Skipped)
	}
	got := receivableQueryRow(test2, db, "acc-a", 800)
	if got["situacao"] != "aberto" || got["valor_cents"] != int64(20075) || got["saldo_cents"] != int64(20075) || got["contato_id"] != int64(801) || got["numero_banco"] != "B1" || got["quantidade_parcelas_antecipadas"] != int64(1) || got["detail_state"] != "list" || got["list_seen_at"] == nil || got["detail_synced_at"] != nil {
		test2.Fatalf("list row: %v", got)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 801").Scan(&stub); err != nil || stub != 1 {
		test2.Fatalf("missing contact stub: %v %v", stub, err)
	}
	detail := json.RawMessage(`{"id": 800, "situacao": "parcial", "data": "2024-01-02", "dataVencimento": "2024-02-02", "dataCompetencia": "2024-01-01", "dataLiquidacao": "2024-01-20", "diaVencimento": 5, "diaSemanaVencimento": 3, "numeroDocumento": "NF2", "numeroBanco": "B1", "ocorrencia": "M", "quantidadeParcelas": 3, "quantidadeParcelasAntecipadas": 1, "valor": 12.345, "saldo": 2.5, "valorPago": 10, "multa": 1.25, "juros": 0.1, "taxa": 0.75, "linkBoleto": "http://boleto", "cliente": {"id": 801}, "categoria": {"id": 802}, "formaRecebimento": {"id": 803}, "historico": "Venda"}`)
	receipts := []json.RawMessage{
		json.RawMessage(`{"id": 1, "data": "2024-01-20", "idConta": "C9", "valorPago": 10, "valorTaxa": 0.5, "valorJuro": 0.1, "valorDesconto": 0, "valorAcrescimo": 0.2, "tipo": 1}`),
		json.RawMessage(`{"id": 2, "data": "2024-01-21", "valorPago": 1}`),
	}
	markers := []json.RawMessage{json.RawMessage(`{"descricao": "vip"}`)}
	if _, err := WriteReceivableDetail(ctx, db, "acc-a", detail, receipts, markers, testNow); err != nil {
		test2.Fatal(err)
	}
	got = receivableQueryRow(test2, db, "acc-a", 800)
	if got["detail_state"] != "detail" || got["valor_cents"] != int64(1235) || got["valor_pago_cents"] != int64(1000) || got["taxa_cents"] != int64(75) || got["multa_cents"] != int64(125) || got["juros_cents"] != int64(10) || got["saldo_cents"] != int64(250) {
		test2.Fatalf("detail money: %v", got)
	}
	if got["ocorrencia"] != "M" || got["link_boleto"] != "http://boleto" || got["categoria_id"] != int64(802) || got["forma_recebimento_id"] != int64(803) || got["data_competencia"] != "2024-01-01" || got["data_liquidacao"] != "2024-01-20" {
		test2.Fatalf("detail fields: %v", got)
	}
	if count(test2, db, "SELECT count(*) FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 800") != 2 {
		test2.Fatal("receipts not written")
	}
	if count(test2, db, "SELECT count(*) FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 800 AND receipt_id = 1 AND valor_pago_cents = 1000 AND valor_taxa_cents = 50 AND id_conta = 'C9' AND tipo = 1") != 1 {
		test2.Fatal("receipt row wrong")
	}
	if count(test2, db, "SELECT count(*) FROM receivable_markers WHERE account_id = 'acc-a' AND receivable_id = 800 AND position = 0 AND descricao = 'vip'") != 1 {
		test2.Fatal("markers not written")
	}
	if count(test2, db, "SELECT count(*) FROM receipt_methods WHERE account_id = 'acc-a' AND id = 803 AND is_stub = 1") != 1 {
		test2.Fatal("missing forma stub")
	}
	if _, err := WriteReceivableList(ctx, db, "acc-a", list, testNow2); err != nil {
		test2.Fatal(err)
	}
	got = receivableQueryRow(test2, db, "acc-a", 800)
	if got["detail_state"] != "detail" || got["valor_pago_cents"] != int64(1000) || got["taxa_cents"] != int64(75) || got["forma_recebimento_id"] != int64(803) {
		test2.Fatalf("list destroyed detail: %v", got)
	}
	if count(test2, db, "SELECT count(*) FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 800") != 2 || count(test2, db, "SELECT count(*) FROM receivable_markers WHERE account_id = 'acc-a' AND receivable_id = 800") != 1 {
		test2.Fatal("list touched children")
	}
	fkClean(test2, db)
}

func TestReceivableChildrenReplace(test3 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test3)
	detail := json.RawMessage(`{"id": 810, "situacao": "aberto", "valor": 5, "saldo": 5, "juros": 0, "multa": 0, "valorPago": 0, "taxa": 0}`)
	first := []json.RawMessage{json.RawMessage(`{"id": 1, "valorPago": 1, "valorTaxa": 0, "valorJuro": 0, "valorDesconto": 0, "valorAcrescimo": 0}`)}
	if _, err := WriteReceivableDetail(ctx, db, "acc-a", detail, first, []json.RawMessage{json.RawMessage(`{"descricao": "a"}`), json.RawMessage(`{"descricao": "b"}`)}, testNow); err != nil {
		test3.Fatal(err)
	}
	second := []json.RawMessage{json.RawMessage(`{"id": 2, "valorPago": 2, "valorTaxa": 0, "valorJuro": 0, "valorDesconto": 0, "valorAcrescimo": 0}`)}
	if _, err := WriteReceivableReceipts(ctx, db, "acc-a", 810, second, testNow2); err != nil {
		test3.Fatal(err)
	}
	if count(test3, db, "SELECT count(*) FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 810 AND receipt_id = 2 AND valor_pago_cents = 200") != 1 || count(test3, db, "SELECT count(*) FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 810") != 1 {
		test3.Fatal("receipts not replaced")
	}
	if _, err := WriteReceivableMarkers(ctx, db, "acc-a", 810, nil, testNow2); err != nil {
		test3.Fatal(err)
	}
	if count(test3, db, "SELECT count(*) FROM receivable_markers WHERE account_id = 'acc-a' AND receivable_id = 810") != 0 {
		test3.Fatal("markers not replaced")
	}
	if _, err := WriteReceivableDetail(ctx, db, "acc-a", detail, []json.RawMessage{}, nil, testNow2); err != nil {
		test3.Fatal(err)
	}
	if count(test3, db, "SELECT count(*) FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 810") != 0 {
		test3.Fatal("detail did not replace receipts")
	}
	fkClean(test3, db)
}

func TestReceivableCrossAccount(test4 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test4)
	if _, err := db.ExecContext(ctx, "INSERT INTO receivables(account_id, id) VALUES('acc-a', 820)"); err != nil {
		test4.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO receivable_receipts(account_id, receivable_id, receipt_id) VALUES('acc-b', 820, 1)"); err == nil {
		test4.Fatal("cross-account receipt accepted")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO receivable_markers(account_id, receivable_id, position) VALUES('acc-b', 820, 0)"); err == nil {
		test4.Fatal("cross-account marker accepted")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id) VALUES('acc-b', 821)"); err != nil {
		test4.Fatal(err)
	}
	if _, err := WriteReceivableDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 822, "situacao": "aberto", "cliente": {"id": 821}, "valor": 1, "saldo": 1, "juros": 0, "multa": 0, "valorPago": 0, "taxa": 0}`), nil, nil, testNow); err != nil {
		test4.Fatal(err)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 821").Scan(&stub); err != nil || stub != 1 {
		test4.Fatalf("same-account stub: %v %v", stub, err)
	}
	fkClean(test4, db)
}

func TestReceivableInvalidEnum(test5 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test5)
	for _, raw := range []json.RawMessage{
		json.RawMessage(`{"id": 830, "situacao": "bogus"}`),
		json.RawMessage(`{"id": 830, "situacao": "aberto", "ocorrencia": "X", "valor": 1, "saldo": 1, "juros": 0, "multa": 0, "valorPago": 0, "taxa": 0}`),
		json.RawMessage(`{"id": 830, "situacao": "aberto", "diaSemanaVencimento": 9, "valor": 1, "saldo": 1, "juros": 0, "multa": 0, "valorPago": 0, "taxa": 0}`),
	} {
		if _, err := WriteReceivableDetail(ctx, db, "acc-a", raw, nil, nil, testNow); err == nil {
			test5.Fatalf("invalid enum must fail: %s", raw)
		}
	}
	if _, err := WriteReceivableList(ctx, db, "acc-a", json.RawMessage(`{"id": 831, "situacao": "bogus"}`), testNow); err == nil {
		test5.Fatal("invalid list enum must fail")
	}
	if sELECTCountFROMReceivablesWHEREAccountIdAccAANDIdIN830831 := count(test5, db, "SELECT count(*) FROM receivables WHERE account_id = 'acc-a' AND id IN (830, 831)"); sELECTCountFROMReceivablesWHEREAccountIdAccAANDIdIN830831 != 0 {
		test5.Fatalf("rejected write must store nothing: %d", sELECTCountFROMReceivablesWHEREAccountIdAccAANDIdIN830831)
	}
	fkClean(test5, db)
}

func TestReceivableBadMoney(test6 *testing.T) {
	ctx := context.Background()
	db := openTestDB(test6)
	res, err := WriteReceivableDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 840, "situacao": "aberto", "valor": "abc", "saldo": -5, "taxa": 10.005, "juros": 0, "multa": 0, "valorPago": 0}`), []json.RawMessage{json.RawMessage(`{"id": 1, "valorPago": "nope", "valorTaxa": 0, "valorJuro": 0, "valorDesconto": 0, "valorAcrescimo": 0}`)}, nil, testNow)
	if err != nil {
		test6.Fatal(err)
	}
	if !has(res.Skipped, "valor") || !has(res.Skipped, "saldo") || !has(res.Skipped, "recebimentos.valorPago") {
		test6.Fatalf("bad money must be counted: %v", res.Skipped)
	}
	got := receivableQueryRow(test6, db, "acc-a", 840)
	if got["valor_cents"] != nil || got["saldo_cents"] != nil {
		test6.Fatalf("bad money must be NULL, never 0: %v", got)
	}
	if got["taxa_cents"] != int64(1001) {
		test6.Fatalf("money rounding: %v", got["taxa_cents"])
	}
	var receiptTotal any
	if err := db.QueryRowContext(ctx, "SELECT valor_pago_cents FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 840 AND receipt_id = 1").Scan(&receiptTotal); err != nil {
		test6.Fatal(err)
	}
	if receiptTotal != nil {
		test6.Fatalf("bad receipt money must be NULL: %v", receiptTotal)
	}
	fkClean(test6, db)
}
func TestReceivableDetailKeepsChildrenWhenNotFetched(test *testing.T) {
	contextValue := context.Background()
	database := openTestDB(test)
	detail := json.RawMessage(`{"id": 990}`)
	receipts := []json.RawMessage{json.RawMessage(`{"id": 1}`)}
	markers := []json.RawMessage{json.RawMessage(`{"descricao": "marker"}`)}
	if _, err := WriteReceivableDetail(contextValue, database, "acc-a", detail, receipts, markers, testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteReceivableDetail(contextValue, database, "acc-a", detail, nil, nil, testNow2); err != nil {
		test.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 990 AND receipt_id = 1", "SELECT count(*) FROM receivable_markers WHERE account_id = 'acc-a' AND receivable_id = 990 AND descricao = 'marker'"} {
		var actual int
		if err := database.QueryRowContext(contextValue, query).Scan(&actual); err != nil {
			test.Fatal(err)
		}
		if actual != 1 {
			test.Errorf("%s: got %d rows, want 1", query, actual)
		}
	}
}
func TestReceivableDetailEmptySliceClearsChildren(test *testing.T) {
	contextValue := context.Background()
	database := openTestDB(test)
	detail := json.RawMessage(`{"id": 990}`)
	receipts := []json.RawMessage{json.RawMessage(`{"id": 1}`)}
	markers := []json.RawMessage{json.RawMessage(`{"descricao": "marker"}`)}
	if _, err := WriteReceivableDetail(contextValue, database, "acc-a", detail, receipts, markers, testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteReceivableDetail(contextValue, database, "acc-a", detail, []json.RawMessage{}, []json.RawMessage{}, testNow2); err != nil {
		test.Fatal(err)
	}
	for _, query := range []string{"SELECT count(*) FROM receivable_receipts WHERE account_id = 'acc-a' AND receivable_id = 990 AND receipt_id = 1", "SELECT count(*) FROM receivable_markers WHERE account_id = 'acc-a' AND receivable_id = 990 AND descricao = 'marker'"} {
		var actual int
		if err := database.QueryRowContext(contextValue, query).Scan(&actual); err != nil {
			test.Fatal(err)
		}
		if actual != 0 {
			test.Errorf("%s: got %d rows, want 0", query, actual)
		}
	}
}
