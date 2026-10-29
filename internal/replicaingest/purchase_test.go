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

func purchaseDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "replica.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	ctx := context.Background()
	if _, err = db.Exec("PRAGMA foreign_keys=ON; CREATE TABLE accounts(id TEXT PRIMARY KEY); INSERT INTO accounts VALUES('a'),('b')"); err != nil {
		t.Fatal(err)
	}
	if err = replica.Apply(ctx, db); err != nil {
		t.Fatal(err)
	}
	return db
}
func TestPurchaseLifecycle(t *testing.T) {
	db := purchaseDB(t)
	ctx := context.Background()
	now := time.Now()
	write := func(detail bool, s string) Result {
		t.Helper()
		var r Result
		var e error
		if detail {
			r, e = purchaseWriteDetail(ctx, db, "a", json.RawMessage(s), now)
		} else {
			r, e = purchaseWriteList(ctx, db, "a", json.RawMessage(s), now)
		}
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	write(false, `{"id":1,"numero":"5","contato":{"id":2},"itens":[{"produto":{"id":3}}]}`)
	write(true, `{"id":1,"numeroPedido":"detail","itens":[{"produto":{"id":3},"preco":1.235}],"parcelas":[{"numero":4,"valor":2,"contaContabil":{"id":8}}]}`)
	var state, number string
	var cents, count, stub int
	if e := db.QueryRow(`SELECT detail_state,numero_pedido FROM purchase_order WHERE account_id='a' AND id=1`).Scan(&state, &number); e != nil || state != "detail" || number != "detail" {
		t.Fatalf("state %s number %s err %v", state, number, e)
	}
	if e := db.QueryRow(`SELECT unit_price_cents FROM purchase_order_item`).Scan(&cents); e != nil || cents != 124 {
		t.Fatalf("cents %d %v", cents, e)
	}
	if e := db.QueryRow(`SELECT is_stub FROM accounting_accounts WHERE account_id='a' AND id=8`).Scan(&stub); e != nil || stub != 1 {
		t.Fatalf("stub %d %v", stub, e)
	}
	write(false, `{"id":1,"numero":"6"}`)
	if e := db.QueryRow(`SELECT count(*) FROM purchase_order_item`).Scan(&count); e != nil || count != 1 {
		t.Fatal(count, e)
	}
	if e := db.QueryRow(`SELECT detail_state FROM purchase_order`).Scan(&state); e != nil || state != "detail" {
		t.Fatal(state, e)
	}
	write(true, `{"id":1,"itens":[],"parcelas":[]}`)
	if e := db.QueryRow(`SELECT (SELECT count(*) FROM purchase_order_item)+(SELECT count(*) FROM purchase_order_installment)`).Scan(&count); e != nil || count != 0 {
		t.Fatal(count, e)
	}
	if _, e := db.Exec(`INSERT INTO purchase_order_item(account_id,purchase_order_id,position) VALUES('b',1,0)`); e == nil {
		t.Fatal("cross-account FK accepted")
	}
}
func TestPurchaseInvalidEnumAndMoney(t *testing.T) {
	db := purchaseDB(t)
	ctx := context.Background()
	if _, e := purchaseWriteDetail(ctx, db, "a", json.RawMessage(`{"id":2,"situacao":"9","contato":{"id":4}}`), time.Now()); e == nil {
		t.Fatal("invalid enum accepted")
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM purchase_order`).Scan(&n)
	if n != 0 {
		t.Fatal(n)
	}
	r, e := purchaseWriteDetail(ctx, db, "a", json.RawMessage(`{"id":2,"frete":"bad"}`), time.Now())
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(strings.Join(r.Skipped, ","), "frete") {
		t.Fatal(r)
	}
	var v sql.NullInt64
	if e = db.QueryRow(`SELECT freight_cents FROM purchase_order`).Scan(&v); e != nil || v.Valid {
		t.Fatal(v, e)
	}
}
