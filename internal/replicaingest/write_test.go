package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replica"
	_ "modernc.org/sqlite"
)

var testNow = time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)
var testNextDayNow = time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)

// openTestDB opens a temp-file SQLite database with the same driver the
// replica uses and applies the replica schema first.
func openTestDB(test *testing.T) *sql.DB {
	test.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	test.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		test.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		test.Fatal(err)
	}
	if err := replica.Apply(ctx, db); err != nil {
		test.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO accounts(id) VALUES('acc-a'), ('acc-b')"); err != nil {
		test.Fatal(err)
	}
	return db
}

func queryProduct(test *testing.T, db *sql.DB, account string, id int64) map[string]any {
	test.Helper()
	cols := []string{"sku", "descricao", "preco_cents", "preco_custo_medio_cents", "observacoes", "estoque_localizacao", "detail_state", "is_stub", "list_seen_at", "detail_synced_at"}
	row := db.QueryRowContext(context.Background(), "SELECT sku, descricao, preco_cents, preco_custo_medio_cents, observacoes, estoque_localizacao, detail_state, is_stub, list_seen_at, detail_synced_at FROM products WHERE account_id = ? AND id = ?", account, id)
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for position := range vals {
		ptrs[position] = &vals[position]
	}
	if err := row.Scan(ptrs...); err != nil {
		test.Fatal(err)
	}
	out := map[string]any{}
	for resultPosition, column := range cols {
		out[column] = vals[resultPosition]
	}
	return out
}

func count(test *testing.T, db *sql.DB, query string, args ...any) int {
	test.Helper()
	var rowCount int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&rowCount); err != nil {
		test.Fatal(err)
	}
	return rowCount
}

func fkClean(test *testing.T, db *sql.DB) {
	test.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA foreign_key_check")
	if err != nil {
		test.Fatal(err)
	}
	defer rows.Close()
	violations := 0
	for rows.Next() {
		violations++
	}
	if err := rows.Err(); err != nil {
		test.Fatal(err)
	}
	if violations != 0 {
		test.Fatalf("foreign_key_check reported %d violations", violations)
	}
}

func TestProductListThenDetail(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	list := json.RawMessage(`{"id": 100, "sku": "SKU-1", "descricao": "Widget", "tipo": "S", "situacao": "A", "unidade": "un", "gtin": "123", "precos": {"preco": 10}, "estoque": {"localizacao": "A1"}, "tipoVariacao": "N"}`)
	if _, err := WriteProductList(ctx, db, "acc-a", list, testNow); err != nil {
		test.Fatal(err)
	}
	got := queryProduct(test, db, "acc-a", 100)
	if got["sku"] != "SKU-1" || got["detail_state"] != "list" {
		test.Fatalf("list row: %v", got)
	}
	if got["preco_custo_medio_cents"] != nil || got["observacoes"] != nil {
		test.Fatalf("detail-only columns must be NULL: %v", got)
	}
	if got["list_seen_at"] != "2026-09-15T09:00:00-03:00" {
		test.Fatalf("list_seen_at: %v", got["list_seen_at"])
	}
	detail := json.RawMessage(`{
		"id": 100, "descricao": "Widget Pro", "observacoes": "obs",
		"descricaoComplementar": "big", "origem": "1",
		"categoria": {"id": 5, "nome": "Cat", "caminhoCompleto": "All > Cat"},
		"marca": {"id": 6, "nome": "Brand"},
		"precos": {"precoCustoMedio": 7.5},
		"estoque": {"controlar": true, "quantidade": 3},
		"variacoes": [{"id": 11, "sku": "V-1", "precos": {"preco": 12}, "grade": [{"chave": "cor", "valor": "azul"}]}],
		"fornecedores": [{"id": 200, "nome": "Sup"}],
		"tags": [{"id": 30, "nome": "Tag", "idGrupoTag": 31, "nomeGrupoTag": "Grp"}],
		"seo": {"titulo": "T", "keywords": ["k1"]}
	}`)
	if _, err := WriteProductDetail(ctx, db, "acc-a", detail, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	got = queryProduct(test, db, "acc-a", 100)
	if got["sku"] != "SKU-1" {
		test.Fatalf("detail must keep list fields it does not carry: %v", got)
	}
	if got["descricao"] != "Widget Pro" || got["observacoes"] != "obs" {
		test.Fatalf("detail fields: %v", got)
	}
	if got["preco_custo_medio_cents"] != int64(750) {
		test.Fatalf("custo medio: %v", got["preco_custo_medio_cents"])
	}
	if got["detail_state"] != "detail" || got["detail_synced_at"] != "2026-09-16T09:00:00-03:00" {
		test.Fatalf("detail state: %v", got)
	}
	if variationCount := count(test, db, "SELECT count(*) FROM product_variations WHERE account_id = 'acc-a' AND product_id = 100"); variationCount != 1 {
		test.Fatalf("variations: %d", variationCount)
	}
	if gradeCount := count(test, db, "SELECT count(*) FROM variation_grades WHERE account_id = 'acc-a' AND product_id = 100"); gradeCount != 1 {
		test.Fatalf("grades: %d", gradeCount)
	}
	var catName string
	if err := db.QueryRowContext(ctx, "SELECT descricao FROM categories WHERE account_id = 'acc-a' AND id = 5").Scan(&catName); err != nil || catName != "Cat" {
		test.Fatalf("category stub: %q %v", catName, err)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 200").Scan(&stub); err != nil || stub != 1 {
		test.Fatalf("supplier stub: %v %v", stub, err)
	}
	fkClean(test, db)
	// A second detail with no variations removes the old children.
	emptyDetail := json.RawMessage(`{"id": 100, "variacoes": [], "fornecedores": [], "tags": [], "kit": []}`)
	if _, err := WriteProductDetail(ctx, db, "acc-a", emptyDetail, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if remainingVariationCount := count(test, db, "SELECT count(*) FROM product_variations WHERE account_id = 'acc-a' AND product_id = 100"); remainingVariationCount != 0 {
		test.Fatalf("old variations must be gone: %d", remainingVariationCount)
	}
	if remainingGradeCount := count(test, db, "SELECT count(*) FROM variation_grades WHERE account_id = 'acc-a' AND product_id = 100"); remainingGradeCount != 0 {
		test.Fatalf("old grades must be gone: %d", remainingGradeCount)
	}
	got = queryProduct(test, db, "acc-a", 100)
	if got["descricao"] != "Widget Pro" {
		test.Fatalf("second detail must keep carried values: %v", got)
	}
	fkClean(test, db)
}

func TestProductListDoesNotChangeDetailState(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	if _, err := WriteProductDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 101, "descricao": "D", "observacoes": "keep"}`), testNow); err != nil {
		test.Fatal(err)
	}
	if _, err := WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id": 101, "sku": "S", "descricao": "D2"}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	got := queryProduct(test, db, "acc-a", 101)
	if got["detail_state"] != "detail" {
		test.Fatalf("list write changed detail_state: %v", got)
	}
	if got["observacoes"] != "keep" {
		test.Fatalf("list write overwrote a detail field: %v", got)
	}
	if got["descricao"] != "D2" || got["sku"] != "S" {
		test.Fatalf("list fields not updated: %v", got)
	}
	if got["list_seen_at"] != "2026-09-16T09:00:00-03:00" {
		test.Fatalf("list_seen_at: %v", got)
	}
	if got["detail_synced_at"] != "2026-09-15T09:00:00-03:00" {
		test.Fatalf("detail_synced_at must be untouched: %v", got)
	}
}

func TestStubReplacedByRealRow(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	stock := json.RawMessage(`{"idProduto": 500, "sku": "S500", "nome": "Stock Widget", "depositos": [{"id": 7, "nome": "Main", "desconsiderar": false, "saldo": 10, "reservado": 2, "disponivel": 8}]}`)
	_, err := WriteStock(ctx, db, "acc-a", stock, testNow)
	if err != nil {
		test.Fatal(err)
	}
	got := queryProduct(test, db, "acc-a", 500)
	if got["is_stub"] != int64(1) || got["descricao"] != "Stock Widget" {
		test.Fatalf("stub: %v", got)
	}
	if _, err := WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id": 500, "sku": "S500", "descricao": "Real Widget", "tipo": "S", "situacao": "A"}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	got = queryProduct(test, db, "acc-a", 500)
	if got["is_stub"] != int64(0) || got["descricao"] != "Real Widget" {
		test.Fatalf("real row must replace stub: %v", got)
	}
	var count int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM products WHERE account_id = 'acc-a' AND id = 500").Scan(&count); err != nil || count != 1 {
		test.Fatalf("exactly one row: %d %v", count, err)
	}
	fkClean(test, db)
}

func TestStockWrite(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	stock := json.RawMessage(`{"idProduto": 501, "sku": "S501", "nome": "W", "localizacao": "L1", "depositos": [{"id": 7, "nome": "Main", "desconsiderar": true, "saldo": 10.5, "reservado": 2, "disponivel": 8.5}, {"id": 8, "nome": "Sec", "saldo": 1}]}`)
	if _, err := WriteStock(ctx, db, "acc-a", stock, testNow); err != nil {
		test.Fatal(err)
	}
	if initialBalanceCount := count(test, db, "SELECT count(*) FROM stock_balance WHERE account_id = 'acc-a' AND product_id = 501"); initialBalanceCount != 2 {
		test.Fatalf("balances: %d", initialBalanceCount)
	}
	var balance, available float64
	var ignoreBalance int
	var snapshot string
	if err := db.QueryRowContext(ctx, "SELECT saldo, disponivel, desconsiderar, snapshot_at FROM stock_balance WHERE account_id = 'acc-a' AND product_id = 501 AND deposit_id = 7").Scan(&balance, &available, &ignoreBalance, &snapshot); err != nil {
		test.Fatal(err)
	}
	if balance != 10.5 || available != 8.5 || ignoreBalance != 1 || snapshot != "2026-09-15T09:00:00-03:00" {
		test.Fatalf("balance row: %v %v %v %q", balance, available, ignoreBalance, snapshot)
	}
	got := queryProduct(test, db, "acc-a", 501)
	if got["estoque_localizacao"] != "L1" {
		test.Fatalf("location: %v", got)
	}
	// A second snapshot replaces the per-deposit rows.
	updatedStock := json.RawMessage(`{"idProduto": 501, "depositos": [{"id": 7, "nome": "Main", "saldo": 3}]}`)
	if _, err := WriteStock(ctx, db, "acc-a", updatedStock, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if updatedBalanceCount := count(test, db, "SELECT count(*) FROM stock_balance WHERE account_id = 'acc-a' AND product_id = 501"); updatedBalanceCount != 1 {
		test.Fatalf("snapshot must replace rows: %d", updatedBalanceCount)
	}
	fkClean(test, db)
}

func TestCostsWrite(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	items := []json.RawMessage{
		json.RawMessage(`{"data": "2024-06-01", "precoCusto": 5, "precoVenda": 10, "custoMedio": 5, "impostosRecuperaveis": 1, "saldoAnterior": 2, "saldoAtual": 7}`),
		json.RawMessage(`{"precoCusto": 1}`),
	}
	res, err := WriteProductCosts(ctx, db, "acc-a", 100, items, testNow)
	if err != nil {
		test.Fatal(err)
	}
	if !has(res.Skipped, "data") {
		test.Fatalf("dateless item must be counted: %v", res.Skipped)
	}
	var costCents, saleCents int64
	var balanceBefore, balanceAfter float64
	if err := db.QueryRowContext(ctx, "SELECT cost_cents, sale_price_cents, balance_before, balance_after FROM product_cost_history WHERE account_id = 'acc-a' AND product_id = 100 AND recorded_on = '2024-06-01'").Scan(&costCents, &saleCents, &balanceBefore, &balanceAfter); err != nil {
		test.Fatal(err)
	}
	if costCents != 500 || saleCents != 1000 || balanceBefore != 2 || balanceAfter != 7 {
		test.Fatalf("cost row: %d %d %v %v", costCents, saleCents, balanceBefore, balanceAfter)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 100").Scan(&stub); err != nil || stub != 1 {
		test.Fatalf("product stub: %v %v", stub, err)
	}
	// Same date merges instead of duplicating.
	if _, err := WriteProductCosts(ctx, db, "acc-a", 100, []json.RawMessage{json.RawMessage(`{"data": "2024-06-01", "precoCusto": 6}`)}, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT cost_cents FROM product_cost_history WHERE account_id = 'acc-a' AND product_id = 100 AND recorded_on = '2024-06-01'").Scan(&costCents); err != nil || costCents != 600 {
		test.Fatalf("merge: %d %v", costCents, err)
	}
	if costHistoryCount := count(test, db, "SELECT count(*) FROM product_cost_history WHERE account_id = 'acc-a' AND product_id = 100"); costHistoryCount != 1 {
		test.Fatalf("rows: %d", costHistoryCount)
	}
	fkClean(test, db)
}

func TestContactListThenDetail(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	list := json.RawMessage(`{"id": 900, "codigo": "C1", "nome": "ACME", "email": "a@b.c", "tipoPessoa": "J", "situacao": "B", "statusCrm": "C", "endereco": {"endereco": "Rua", "uf": "SP"}, "vendedor": {"id": 50, "nome": "Sam"}}`)
	if _, err := WriteContactList(ctx, db, "acc-a", list, testNow); err != nil {
		test.Fatal(err)
	}
	var state string
	var seller sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT detail_state, seller_id FROM contacts WHERE account_id = 'acc-a' AND id = 900").Scan(&state, &seller); err != nil {
		test.Fatal(err)
	}
	if state != "list" || !seller.Valid || seller.Int64 != 50 {
		test.Fatalf("list row: %q %v", state, seller)
	}
	if initialPersonCount := count(test, db, "SELECT count(*) FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900"); initialPersonCount != 0 {
		test.Fatalf("list write must not touch children: %d", initialPersonCount)
	}
	detail := json.RawMessage(`{
		"id": 900, "nome": "ACME Ltd", "emailNfe": "n@b.c", "sexo": "masculino",
		"estadoCivil": 1, "limiteCredito": 20.5, "dataNascimento": "1990-05-06",
		"enderecoCobranca": {"endereco": "Rua C", "uf": "RJ"},
		"contatos": [{"id": 1, "nome": "Ana", "email": "a@x"}, {"id": 2, "nome": "Bob"}],
		"tipos": [{"id": 3, "descricao": "Cliente"}]
	}`)
	if _, err := WriteContactDetail(ctx, db, "acc-a", detail, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	var nome, email, birthDate, addressUF, billingUF string
	var creditLimit int64
	if err := db.QueryRowContext(ctx, "SELECT nome, email, data_nascimento, endereco_uf, endereco_cobranca_uf, limite_credito_cents, detail_state FROM contacts WHERE account_id = 'acc-a' AND id = 900").Scan(&nome, &email, &birthDate, &addressUF, &billingUF, &creditLimit, &state); err != nil {
		test.Fatal(err)
	}
	if nome != "ACME Ltd" || email != "a@b.c" || birthDate != "1990-05-06" || addressUF != "SP" || billingUF != "RJ" || creditLimit != 2050 || state != "detail" {
		test.Fatalf("detail row: %q %q %q %q %q %d %q", nome, email, birthDate, addressUF, billingUF, creditLimit, state)
	}
	if personCount := count(test, db, "SELECT count(*) FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900"); personCount != 2 {
		test.Fatalf("persons: %d", personCount)
	}
	// A second detail replaces the children.
	updatedDetail := json.RawMessage(`{"id": 900, "contatos": [{"id": 2, "nome": "Bob"}], "tipos": []}`)
	if _, err := WriteContactDetail(ctx, db, "acc-a", updatedDetail, testNextDayNow); err != nil {
		test.Fatal(err)
	}
	if remainingPersonCount := count(test, db, "SELECT count(*) FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900"); remainingPersonCount != 1 {
		test.Fatalf("old persons must be gone: %d", remainingPersonCount)
	}
	var personName string
	if err := db.QueryRowContext(ctx, "SELECT nome FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900").Scan(&personName); err != nil || personName != "Bob" {
		test.Fatalf("remaining person: %q %v", personName, err)
	}
	if remainingTypeLinkCount := count(test, db, "SELECT count(*) FROM contact_type_links WHERE account_id = 'acc-a' AND contact_id = 900"); remainingTypeLinkCount != 0 {
		test.Fatalf("old type links must be gone: %d", remainingTypeLinkCount)
	}
	// A list write after the detail keeps detail fields and state.
	if _, err := WriteContactList(ctx, db, "acc-a", json.RawMessage(`{"id": 900, "nome": "ACME 3", "telefone": "t"}`), testNextDayNow); err != nil {
		test.Fatal(err)
	}
	var emailNfe sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT nome, email_nfe, detail_state FROM contacts WHERE account_id = 'acc-a' AND id = 900").Scan(&nome, &emailNfe, &state); err != nil {
		test.Fatal(err)
	}
	if nome != "ACME 3" || !emailNfe.Valid || emailNfe.String != "n@b.c" || state != "detail" {
		test.Fatalf("after list: %q %v %q", nome, emailNfe, state)
	}
	if preservedPersonCount := count(test, db, "SELECT count(*) FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900"); preservedPersonCount != 1 {
		test.Fatalf("list write must not touch children: %d", preservedPersonCount)
	}
	fkClean(test, db)
}

func TestCrossAccountIsolation(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	// A seller that exists only in acc-b.
	if _, err := db.ExecContext(ctx, "INSERT INTO sellers(account_id, id) VALUES('acc-b', 77)"); err != nil {
		test.Fatal(err)
	}
	// A contact in acc-a naming that seller id gets a same-account stub,
	// never a reference into acc-b.
	if _, err := WriteContactDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 901, "nome": "X", "vendedor": {"id": 77}}`), testNow); err != nil {
		test.Fatal(err)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM sellers WHERE account_id = 'acc-a' AND id = 77").Scan(&stub); err != nil || stub != 1 {
		test.Fatalf("same-account stub: %v %v", stub, err)
	}
	fkClean(test, db)
	// A raw row pointing at the other account's seller is rejected by the
	// composite foreign key.
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id, seller_id) VALUES('acc-a', 902, 78)"); err == nil {
		test.Fatal("cross-account reference should have been rejected")
	} else if _, err := db.ExecContext(ctx, "INSERT INTO sellers(account_id, id) VALUES('acc-b', 78)"); err != nil {
		test.Fatal(err)
	} else if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id, seller_id) VALUES('acc-a', 902, 78)"); err == nil {
		test.Fatal("cross-account reference should have been rejected even when the id exists elsewhere")
	}
}

func TestInvalidEnumRejected(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	if _, err := WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id": 1, "tipo": "Z"}`), testNow); err == nil {
		test.Fatal("invalid product enum must fail")
	}
	if productCount := count(test, db, "SELECT count(*) FROM products WHERE account_id = 'acc-a' AND id = 1"); productCount != 0 {
		test.Fatalf("rejected write must store nothing: %d", productCount)
	}
	if _, err := WriteContactDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 2, "sexo": "x"}`), testNow); err == nil {
		test.Fatal("invalid contact enum must fail")
	}
	if contactCount := count(test, db, "SELECT count(*) FROM contacts WHERE account_id = 'acc-a' AND id = 2"); contactCount != 0 {
		test.Fatalf("rejected write must store nothing: %d", contactCount)
	}
}

func TestMoneyMissingIsNull(test *testing.T) {
	ctx := context.Background()
	db := openTestDB(test)
	res, err := WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id": 3, "tipo": "S", "situacao": "A", "precos": {"preco": "abc", "precoCusto": -5}}`), testNow)
	if err != nil {
		test.Fatal(err)
	}
	if !has(res.Skipped, "precos.preco") || !has(res.Skipped, "precos.precoCusto") {
		test.Fatalf("bad money must be counted: %v", res.Skipped)
	}
	got := queryProduct(test, db, "acc-a", 3)
	if got["preco_cents"] != nil {
		test.Fatalf("bad money must be NULL, never 0: %v", got["preco_cents"])
	}
}
