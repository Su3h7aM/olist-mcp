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
var testNow2 = time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)

// openTestDB opens a temp-file SQLite database with the same driver the
// replica uses and applies the replica schema first.
func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "replica.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err := replica.Apply(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO accounts(id) VALUES('acc-a'), ('acc-b')"); err != nil {
		t.Fatal(err)
	}
	return db
}

func queryProduct(t *testing.T, db *sql.DB, account string, id int64) map[string]any {
	t.Helper()
	cols := []string{"sku", "descricao", "preco_cents", "preco_custo_medio_cents", "observacoes", "estoque_localizacao", "detail_state", "is_stub", "list_seen_at", "detail_synced_at"}
	row := db.QueryRowContext(context.Background(), "SELECT sku, descricao, preco_cents, preco_custo_medio_cents, observacoes, estoque_localizacao, detail_state, is_stub, list_seen_at, detail_synced_at FROM products WHERE account_id = ? AND id = ?", account, id)
	vals := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := row.Scan(ptrs...); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	for i, c := range cols {
		out[c] = vals[i]
	}
	return out
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func fkClean(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("foreign_key_check reported %d violations", n)
	}
}

func TestProductListThenDetail(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	list := json.RawMessage(`{"id": 100, "sku": "SKU-1", "descricao": "Widget", "tipo": "S", "situacao": "A", "unidade": "un", "gtin": "123", "precos": {"preco": 10}, "estoque": {"localizacao": "A1"}, "tipoVariacao": "N"}`)
	if _, err := WriteProductList(ctx, db, "acc-a", list, testNow); err != nil {
		t.Fatal(err)
	}
	got := queryProduct(t, db, "acc-a", 100)
	if got["sku"] != "SKU-1" || got["detail_state"] != "list" {
		t.Fatalf("list row: %v", got)
	}
	if got["preco_custo_medio_cents"] != nil || got["observacoes"] != nil {
		t.Fatalf("detail-only columns must be NULL: %v", got)
	}
	if got["list_seen_at"] != "2026-09-15T12:00:00Z" {
		t.Fatalf("list_seen_at: %v", got["list_seen_at"])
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
	if _, err := WriteProductDetail(ctx, db, "acc-a", detail, testNow2); err != nil {
		t.Fatal(err)
	}
	got = queryProduct(t, db, "acc-a", 100)
	if got["sku"] != "SKU-1" {
		t.Fatalf("detail must keep list fields it does not carry: %v", got)
	}
	if got["descricao"] != "Widget Pro" || got["observacoes"] != "obs" {
		t.Fatalf("detail fields: %v", got)
	}
	if got["preco_custo_medio_cents"] != int64(750) {
		t.Fatalf("custo medio: %v", got["preco_custo_medio_cents"])
	}
	if got["detail_state"] != "detail" || got["detail_synced_at"] != "2026-09-16T12:00:00Z" {
		t.Fatalf("detail state: %v", got)
	}
	if n := count(t, db, "SELECT count(*) FROM product_variations WHERE account_id = 'acc-a' AND product_id = 100"); n != 1 {
		t.Fatalf("variations: %d", n)
	}
	if n := count(t, db, "SELECT count(*) FROM variation_grades WHERE account_id = 'acc-a' AND product_id = 100"); n != 1 {
		t.Fatalf("grades: %d", n)
	}
	var catName string
	if err := db.QueryRowContext(ctx, "SELECT descricao FROM categories WHERE account_id = 'acc-a' AND id = 5").Scan(&catName); err != nil || catName != "Cat" {
		t.Fatalf("category stub: %q %v", catName, err)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM contacts WHERE account_id = 'acc-a' AND id = 200").Scan(&stub); err != nil || stub != 1 {
		t.Fatalf("supplier stub: %v %v", stub, err)
	}
	fkClean(t, db)
	// A second detail with no variations removes the old children.
	detail2 := json.RawMessage(`{"id": 100, "variacoes": [], "fornecedores": [], "tags": [], "kit": []}`)
	if _, err := WriteProductDetail(ctx, db, "acc-a", detail2, testNow2); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT count(*) FROM product_variations WHERE account_id = 'acc-a' AND product_id = 100"); n != 0 {
		t.Fatalf("old variations must be gone: %d", n)
	}
	if n := count(t, db, "SELECT count(*) FROM variation_grades WHERE account_id = 'acc-a' AND product_id = 100"); n != 0 {
		t.Fatalf("old grades must be gone: %d", n)
	}
	got = queryProduct(t, db, "acc-a", 100)
	if got["descricao"] != "Widget Pro" {
		t.Fatalf("second detail must keep carried values: %v", got)
	}
	fkClean(t, db)
}

func TestProductListDoesNotChangeDetailState(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := WriteProductDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 101, "descricao": "D", "observacoes": "keep"}`), testNow); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id": 101, "sku": "S", "descricao": "D2"}`), testNow2); err != nil {
		t.Fatal(err)
	}
	got := queryProduct(t, db, "acc-a", 101)
	if got["detail_state"] != "detail" {
		t.Fatalf("list write changed detail_state: %v", got)
	}
	if got["observacoes"] != "keep" {
		t.Fatalf("list write overwrote a detail field: %v", got)
	}
	if got["descricao"] != "D2" || got["sku"] != "S" {
		t.Fatalf("list fields not updated: %v", got)
	}
	if got["list_seen_at"] != "2026-09-16T12:00:00Z" {
		t.Fatalf("list_seen_at: %v", got)
	}
	if got["detail_synced_at"] != "2026-09-15T12:00:00Z" {
		t.Fatalf("detail_synced_at must be untouched: %v", got)
	}
}

func TestStubReplacedByRealRow(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	stock := json.RawMessage(`{"idProduto": 500, "sku": "S500", "nome": "Stock Widget", "depositos": [{"id": 7, "nome": "Main", "desconsiderar": false, "saldo": 10, "reservado": 2, "disponivel": 8}]}`)
	_, err := WriteStock(ctx, db, "acc-a", stock, testNow)
	if err != nil {
		t.Fatal(err)
	}
	got := queryProduct(t, db, "acc-a", 500)
	if got["is_stub"] != int64(1) || got["descricao"] != "Stock Widget" {
		t.Fatalf("stub: %v", got)
	}
	if _, err := WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id": 500, "sku": "S500", "descricao": "Real Widget", "tipo": "S", "situacao": "A"}`), testNow2); err != nil {
		t.Fatal(err)
	}
	got = queryProduct(t, db, "acc-a", 500)
	if got["is_stub"] != int64(0) || got["descricao"] != "Real Widget" {
		t.Fatalf("real row must replace stub: %v", got)
	}
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM products WHERE account_id = 'acc-a' AND id = 500").Scan(&n); err != nil || n != 1 {
		t.Fatalf("exactly one row: %d %v", n, err)
	}
	fkClean(t, db)
}

func TestStockWrite(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	stock := json.RawMessage(`{"idProduto": 501, "sku": "S501", "nome": "W", "localizacao": "L1", "depositos": [{"id": 7, "nome": "Main", "desconsiderar": true, "saldo": 10.5, "reservado": 2, "disponivel": 8.5}, {"id": 8, "nome": "Sec", "saldo": 1}]}`)
	if _, err := WriteStock(ctx, db, "acc-a", stock, testNow); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT count(*) FROM stock_balance WHERE account_id = 'acc-a' AND product_id = 501"); n != 2 {
		t.Fatalf("balances: %d", n)
	}
	var saldo, disp float64
	var desconsiderar int
	var snapshot string
	if err := db.QueryRowContext(ctx, "SELECT saldo, disponivel, desconsiderar, snapshot_at FROM stock_balance WHERE account_id = 'acc-a' AND product_id = 501 AND deposit_id = 7").Scan(&saldo, &disp, &desconsiderar, &snapshot); err != nil {
		t.Fatal(err)
	}
	if saldo != 10.5 || disp != 8.5 || desconsiderar != 1 || snapshot != "2026-09-15T12:00:00Z" {
		t.Fatalf("balance row: %v %v %v %q", saldo, disp, desconsiderar, snapshot)
	}
	got := queryProduct(t, db, "acc-a", 501)
	if got["estoque_localizacao"] != "L1" {
		t.Fatalf("location: %v", got)
	}
	// A second snapshot replaces the per-deposit rows.
	stock2 := json.RawMessage(`{"idProduto": 501, "depositos": [{"id": 7, "nome": "Main", "saldo": 3}]}`)
	if _, err := WriteStock(ctx, db, "acc-a", stock2, testNow2); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT count(*) FROM stock_balance WHERE account_id = 'acc-a' AND product_id = 501"); n != 1 {
		t.Fatalf("snapshot must replace rows: %d", n)
	}
	fkClean(t, db)
}

func TestCostsWrite(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	items := []json.RawMessage{
		json.RawMessage(`{"data": "2024-06-01", "precoCusto": 5, "precoVenda": 10, "custoMedio": 5, "impostosRecuperaveis": 1, "saldoAnterior": 2, "saldoAtual": 7}`),
		json.RawMessage(`{"precoCusto": 1}`),
	}
	res, err := WriteProductCosts(ctx, db, "acc-a", 100, items, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !has(res.Skipped, "data") {
		t.Fatalf("dateless item must be counted: %v", res.Skipped)
	}
	var cost, sale int64
	var before, after float64
	if err := db.QueryRowContext(ctx, "SELECT cost_cents, sale_price_cents, balance_before, balance_after FROM product_cost_history WHERE account_id = 'acc-a' AND product_id = 100 AND recorded_on = '2024-06-01'").Scan(&cost, &sale, &before, &after); err != nil {
		t.Fatal(err)
	}
	if cost != 500 || sale != 1000 || before != 2 || after != 7 {
		t.Fatalf("cost row: %d %d %v %v", cost, sale, before, after)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM products WHERE account_id = 'acc-a' AND id = 100").Scan(&stub); err != nil || stub != 1 {
		t.Fatalf("product stub: %v %v", stub, err)
	}
	// Same date merges instead of duplicating.
	if _, err := WriteProductCosts(ctx, db, "acc-a", 100, []json.RawMessage{json.RawMessage(`{"data": "2024-06-01", "precoCusto": 6}`)}, testNow2); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT cost_cents FROM product_cost_history WHERE account_id = 'acc-a' AND product_id = 100 AND recorded_on = '2024-06-01'").Scan(&cost); err != nil || cost != 600 {
		t.Fatalf("merge: %d %v", cost, err)
	}
	if n := count(t, db, "SELECT count(*) FROM product_cost_history WHERE account_id = 'acc-a' AND product_id = 100"); n != 1 {
		t.Fatalf("rows: %d", n)
	}
	fkClean(t, db)
}

func TestContactListThenDetail(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	list := json.RawMessage(`{"id": 900, "codigo": "C1", "nome": "ACME", "email": "a@b.c", "tipoPessoa": "J", "situacao": "B", "statusCrm": "C", "endereco": {"endereco": "Rua", "uf": "SP"}, "vendedor": {"id": 50, "nome": "Sam"}}`)
	if _, err := WriteContactList(ctx, db, "acc-a", list, testNow); err != nil {
		t.Fatal(err)
	}
	var state string
	var seller sql.NullInt64
	if err := db.QueryRowContext(ctx, "SELECT detail_state, seller_id FROM contacts WHERE account_id = 'acc-a' AND id = 900").Scan(&state, &seller); err != nil {
		t.Fatal(err)
	}
	if state != "list" || !seller.Valid || seller.Int64 != 50 {
		t.Fatalf("list row: %q %v", state, seller)
	}
	if n := count(t, db, "SELECT count(*) FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900"); n != 0 {
		t.Fatalf("list write must not touch children: %d", n)
	}
	detail := json.RawMessage(`{
		"id": 900, "nome": "ACME Ltd", "emailNfe": "n@b.c", "sexo": "masculino",
		"estadoCivil": 1, "limiteCredito": 20.5, "dataNascimento": "1990-05-06",
		"enderecoCobranca": {"endereco": "Rua C", "uf": "RJ"},
		"contatos": [{"id": 1, "nome": "Ana", "email": "a@x"}, {"id": 2, "nome": "Bob"}],
		"tipos": [{"id": 3, "descricao": "Cliente"}]
	}`)
	if _, err := WriteContactDetail(ctx, db, "acc-a", detail, testNow2); err != nil {
		t.Fatal(err)
	}
	var nome, email, nasc, uf, cobUf string
	var limite int64
	if err := db.QueryRowContext(ctx, "SELECT nome, email, data_nascimento, endereco_uf, endereco_cobranca_uf, limite_credito_cents, detail_state FROM contacts WHERE account_id = 'acc-a' AND id = 900").Scan(&nome, &email, &nasc, &uf, &cobUf, &limite, &state); err != nil {
		t.Fatal(err)
	}
	if nome != "ACME Ltd" || email != "a@b.c" || nasc != "1990-05-06" || uf != "SP" || cobUf != "RJ" || limite != 2050 || state != "detail" {
		t.Fatalf("detail row: %q %q %q %q %q %d %q", nome, email, nasc, uf, cobUf, limite, state)
	}
	if n := count(t, db, "SELECT count(*) FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900"); n != 2 {
		t.Fatalf("persons: %d", n)
	}
	// A second detail replaces the children.
	detail2 := json.RawMessage(`{"id": 900, "contatos": [{"id": 2, "nome": "Bob"}], "tipos": []}`)
	if _, err := WriteContactDetail(ctx, db, "acc-a", detail2, testNow2); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, "SELECT count(*) FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900"); n != 1 {
		t.Fatalf("old persons must be gone: %d", n)
	}
	var pname string
	if err := db.QueryRowContext(ctx, "SELECT nome FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900").Scan(&pname); err != nil || pname != "Bob" {
		t.Fatalf("remaining person: %q %v", pname, err)
	}
	if n := count(t, db, "SELECT count(*) FROM contact_type_links WHERE account_id = 'acc-a' AND contact_id = 900"); n != 0 {
		t.Fatalf("old type links must be gone: %d", n)
	}
	// A list write after the detail keeps detail fields and state.
	if _, err := WriteContactList(ctx, db, "acc-a", json.RawMessage(`{"id": 900, "nome": "ACME 3", "telefone": "t"}`), testNow2); err != nil {
		t.Fatal(err)
	}
	var emailNfe sql.NullString
	if err := db.QueryRowContext(ctx, "SELECT nome, email_nfe, detail_state FROM contacts WHERE account_id = 'acc-a' AND id = 900").Scan(&nome, &emailNfe, &state); err != nil {
		t.Fatal(err)
	}
	if nome != "ACME 3" || !emailNfe.Valid || emailNfe.String != "n@b.c" || state != "detail" {
		t.Fatalf("after list: %q %v %q", nome, emailNfe, state)
	}
	if n := count(t, db, "SELECT count(*) FROM contact_persons WHERE account_id = 'acc-a' AND contact_id = 900"); n != 1 {
		t.Fatalf("list write must not touch children: %d", n)
	}
	fkClean(t, db)
}

func TestCrossAccountIsolation(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	// A seller that exists only in acc-b.
	if _, err := db.ExecContext(ctx, "INSERT INTO sellers(account_id, id) VALUES('acc-b', 77)"); err != nil {
		t.Fatal(err)
	}
	// A contact in acc-a naming that seller id gets a same-account stub,
	// never a reference into acc-b.
	if _, err := WriteContactDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 901, "nome": "X", "vendedor": {"id": 77}}`), testNow); err != nil {
		t.Fatal(err)
	}
	var stub int
	if err := db.QueryRowContext(ctx, "SELECT is_stub FROM sellers WHERE account_id = 'acc-a' AND id = 77").Scan(&stub); err != nil || stub != 1 {
		t.Fatalf("same-account stub: %v %v", stub, err)
	}
	fkClean(t, db)
	// A raw row pointing at the other account's seller is rejected by the
	// composite foreign key.
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id, seller_id) VALUES('acc-a', 902, 78)"); err == nil {
		t.Fatal("cross-account reference should have been rejected")
	} else if _, err := db.ExecContext(ctx, "INSERT INTO sellers(account_id, id) VALUES('acc-b', 78)"); err != nil {
		t.Fatal(err)
	} else if _, err := db.ExecContext(ctx, "INSERT INTO contacts(account_id, id, seller_id) VALUES('acc-a', 902, 78)"); err == nil {
		t.Fatal("cross-account reference should have been rejected even when the id exists elsewhere")
	}
}

func TestInvalidEnumRejected(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	if _, err := WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id": 1, "tipo": "Z"}`), testNow); err == nil {
		t.Fatal("invalid product enum must fail")
	}
	if n := count(t, db, "SELECT count(*) FROM products WHERE account_id = 'acc-a' AND id = 1"); n != 0 {
		t.Fatalf("rejected write must store nothing: %d", n)
	}
	if _, err := WriteContactDetail(ctx, db, "acc-a", json.RawMessage(`{"id": 2, "sexo": "x"}`), testNow); err == nil {
		t.Fatal("invalid contact enum must fail")
	}
	if n := count(t, db, "SELECT count(*) FROM contacts WHERE account_id = 'acc-a' AND id = 2"); n != 0 {
		t.Fatalf("rejected write must store nothing: %d", n)
	}
}

func TestMoneyMissingIsNull(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	res, err := WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id": 3, "tipo": "S", "situacao": "A", "precos": {"preco": "abc", "precoCusto": -5}}`), testNow)
	if err != nil {
		t.Fatal(err)
	}
	if !has(res.Skipped, "precos.preco") || !has(res.Skipped, "precos.precoCusto") {
		t.Fatalf("bad money must be counted: %v", res.Skipped)
	}
	got := queryProduct(t, db, "acc-a", 3)
	if got["preco_cents"] != nil {
		t.Fatalf("bad money must be NULL, never 0: %v", got["preco_cents"])
	}
}
