package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/su3h7am/olist-mcp/internal/replica"
	_ "modernc.org/sqlite"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func purchaseDB(test *testing.T) *sql.DB {
	test.Helper()
	db, err := sql.Open("sqlite", filepath.Join(test.TempDir(), "replica.db"))
	if err != nil {
		test.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	test.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if _, err = db.Exec("PRAGMA foreign_keys=ON"); err != nil {
		test.Fatal(err)
	}
	if err = replica.Apply(ctx, db); err != nil {
		test.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO accounts(id) VALUES('a'),('b')"); err != nil {
		test.Fatal(err)
	}
	return db
}
func TestPurchaseLifecycle(test *testing.T) {
	db := purchaseDB(test)
	ctx := context.Background()
	now := time.Now()
	write := func(detail bool, text string) Result {
		test.Helper()
		var row Result
		var err error
		if detail {
			row, err = purchaseWriteDetail(ctx, db, "a", json.RawMessage(text), now)
		} else {
			row, err = WriteReferencePurchaseOrder(ctx, db, "a", json.RawMessage(text), now)
		}
		if err != nil {
			test.Fatal(err)
		}
		return row
	}
	write(false, `{"id":1,"numero":"5","contato":{"id":2},"itens":[{"produto":{"id":3}}]}`)
	write(true, `{"id":1,"numeroPedido":"detail","itens":[{"produto":{"id":3},"preco":1.235}],"parcelas":[{"numero":4,"valor":2,"contaContabil":{"id":8}}]}`)
	var state, number string
	var cents, count, stub int
	if err := db.QueryRow(`SELECT detail_state,numero_pedido FROM purchase_order WHERE account_id='a' AND id=1`).Scan(&state, &number); err != nil || state != "detail" || number != "detail" {
		test.Fatalf("state %s number %s err %v", state, number, err)
	}
	if err := db.QueryRow(`SELECT unit_price_cents FROM purchase_order_item`).Scan(&cents); err != nil || cents != 124 {
		test.Fatalf("cents %d %v", cents, err)
	}
	if err := db.QueryRow(`SELECT is_stub FROM accounting_accounts WHERE account_id='a' AND id=8`).Scan(&stub); err != nil || stub != 1 {
		test.Fatalf("stub %d %v", stub, err)
	}
	write(false, `{"id":1,"numero":"6"}`)
	if err := db.QueryRow(`SELECT count(*) FROM purchase_order_item`).Scan(&count); err != nil || count != 1 {
		test.Fatal(count, err)
	}
	if err := db.QueryRow(`SELECT detail_state FROM purchase_order`).Scan(&state); err != nil || state != "detail" {
		test.Fatal(state, err)
	}
	write(true, `{"id":1,"itens":[],"parcelas":[]}`)
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM purchase_order_item)+(SELECT count(*) FROM purchase_order_installment)`).Scan(&count); err != nil || count != 0 {
		test.Fatal(count, err)
	}
	if _, err := db.Exec(`INSERT INTO purchase_order_item(account_id,purchase_order_id,position) VALUES('b',1,0)`); err == nil {
		test.Fatal("cross-account FK accepted")
	}
}
func TestPurchaseInvalidEnumAndMoney(test *testing.T) {
	db := purchaseDB(test)
	ctx := context.Background()
	if _, err := purchaseWriteDetail(ctx, db, "a", json.RawMessage(`{"id":2,"situacao":"9","contato":{"id":4}}`), time.Now()); err == nil {
		test.Fatal("invalid enum accepted")
	}
	var count int
	db.QueryRow(`SELECT count(*) FROM purchase_order`).Scan(&count)
	if count != 0 {
		test.Fatal(count)
	}
	result, err := purchaseWriteDetail(ctx, db, "a", json.RawMessage(`{"id":2,"frete":"bad"}`), time.Now())
	if err != nil {
		test.Fatal(err)
	}
	if !strings.Contains(strings.Join(result.Skipped, ","), "frete") {
		test.Fatal(result)
	}
	var freight sql.NullInt64
	if err = db.QueryRow(`SELECT freight_cents FROM purchase_order`).Scan(&freight); err != nil || freight.Valid {
		test.Fatal(freight, err)
	}
}
func TestPurchaseSnapshotsDoNotMergeContactOrProduct(t *testing.T) {
	db := purchaseDB(t)
	ctx := context.Background()
	if _, err := db.Exec(`INSERT INTO contacts(account_id,id,nome) VALUES('a',2,'Existing contact'); INSERT INTO products(account_id,id,descricao,sku) VALUES('a',4,'Existing product','OLD')`); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"id":1,"contato":{"id":2,"nome":"Document contact","codigo":"C","endereco":{"endereco":"Rua"}},"categoria":{"id":3,"nome":"Category","caminhoCompleto":"A > B"},"itens":[{"produto":{"id":4,"sku":"DOC","descricao":"Document product","tipo":"P"},"quantidade":2,"preco":5}]}`)
	if _, err := purchaseWriteDetail(ctx, db, "a", raw, testNow); err != nil {
		t.Fatal(err)
	}
	var contact, product, sku, snapshot, street, docsku, docproduct string
	if err := db.QueryRow(`SELECT nome FROM contacts WHERE account_id='a' AND id=2`).Scan(&contact); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT descricao, sku FROM products WHERE account_id='a' AND id=4`).Scan(&product, &sku); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT contato_nome, contato_endereco_endereco FROM purchase_order WHERE account_id='a' AND id=1`).Scan(&snapshot, &street); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT produto_sku, produto_descricao FROM purchase_order_item WHERE account_id='a' AND purchase_order_id=1`).Scan(&docsku, &docproduct); err != nil {
		t.Fatal(err)
	}
	if contact != "Existing contact" || product != "Existing product" || sku != "OLD" || snapshot != "Document contact" || street != "Rua" || docsku != "DOC" || docproduct != "Document product" {
		t.Fatalf("identity or snapshot changed: %q %q %q %q %q %q %q", contact, product, sku, snapshot, street, docsku, docproduct)
	}
}
