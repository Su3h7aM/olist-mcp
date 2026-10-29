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
	if _, err = db.Exec("PRAGMA foreign_keys=ON; CREATE TABLE accounts(id TEXT PRIMARY KEY); INSERT INTO accounts VALUES('a'),('b')"); err != nil {
		test.Fatal(err)
	}
	if err = replica.Apply(ctx, db); err != nil {
		test.Fatal(err)
	}
	return db
}
func TestPurchaseLifecycle(test2 *testing.T) {
	db := purchaseDB(test2)
	ctx := context.Background()
	now := time.Now()
	write := func(detail bool, text string) Result {
		test2.Helper()
		var row Result
		var entry error
		if detail {
			row, entry = purchaseWriteDetail(ctx, db, "a", json.RawMessage(text), now)
		} else {
			row, entry = purchaseWriteList(ctx, db, "a", json.RawMessage(text), now)
		}
		if entry != nil {
			test2.Fatal(entry)
		}
		return row
	}
	write(false, `{"id":1,"numero":"5","contato":{"id":2},"itens":[{"produto":{"id":3}}]}`)
	write(true, `{"id":1,"numeroPedido":"detail","itens":[{"produto":{"id":3},"preco":1.235}],"parcelas":[{"numero":4,"valor":2,"contaContabil":{"id":8}}]}`)
	var state, number string
	var cents, count, stub int
	if entry2 := db.QueryRow(`SELECT detail_state,numero_pedido FROM purchase_order WHERE account_id='a' AND id=1`).Scan(&state, &number); entry2 != nil || state != "detail" || number != "detail" {
		test2.Fatalf("state %s number %s err %v", state, number, entry2)
	}
	if entry3 := db.QueryRow(`SELECT unit_price_cents FROM purchase_order_item`).Scan(&cents); entry3 != nil || cents != 124 {
		test2.Fatalf("cents %d %v", cents, entry3)
	}
	if entry4 := db.QueryRow(`SELECT is_stub FROM accounting_accounts WHERE account_id='a' AND id=8`).Scan(&stub); entry4 != nil || stub != 1 {
		test2.Fatalf("stub %d %v", stub, entry4)
	}
	write(false, `{"id":1,"numero":"6"}`)
	if entry5 := db.QueryRow(`SELECT count(*) FROM purchase_order_item`).Scan(&count); entry5 != nil || count != 1 {
		test2.Fatal(count, entry5)
	}
	if entry6 := db.QueryRow(`SELECT detail_state FROM purchase_order`).Scan(&state); entry6 != nil || state != "detail" {
		test2.Fatal(state, entry6)
	}
	write(true, `{"id":1,"itens":[],"parcelas":[]}`)
	if entry7 := db.QueryRow(`SELECT (SELECT count(*) FROM purchase_order_item)+(SELECT count(*) FROM purchase_order_installment)`).Scan(&count); entry7 != nil || count != 0 {
		test2.Fatal(count, entry7)
	}
	if _, entry8 := db.Exec(`INSERT INTO purchase_order_item(account_id,purchase_order_id,position) VALUES('b',1,0)`); entry8 == nil {
		test2.Fatal("cross-account FK accepted")
	}
}
func TestPurchaseInvalidEnumAndMoney(test3 *testing.T) {
	db := purchaseDB(test3)
	ctx := context.Background()
	if _, entry9 := purchaseWriteDetail(ctx, db, "a", json.RawMessage(`{"id":2,"situacao":"9","contato":{"id":4}}`), time.Now()); entry9 == nil {
		test3.Fatal("invalid enum accepted")
	}
	var count2 int
	db.QueryRow(`SELECT count(*) FROM purchase_order`).Scan(&count2)
	if count2 != 0 {
		test3.Fatal(count2)
	}
	row2, entry10 := purchaseWriteDetail(ctx, db, "a", json.RawMessage(`{"id":2,"frete":"bad"}`), time.Now())
	if entry10 != nil {
		test3.Fatal(entry10)
	}
	if !strings.Contains(strings.Join(row2.Skipped, ","), "frete") {
		test3.Fatal(row2)
	}
	var value sql.NullInt64
	if entry10 = db.QueryRow(`SELECT freight_cents FROM purchase_order`).Scan(&value); entry10 != nil || value.Valid {
		test3.Fatal(value, entry10)
	}
}
