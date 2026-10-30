package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteStockDetail(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	fixture := json.RawMessage(`{"id":21,"nome":"Widget","codigo":"W1","unidade":"UN","saldo":12,"reservado":3,"disponivel":9,"localizacao":"A1","depositos":[{"id":7,"nome":"Main","desconsiderar":false,"saldo":11,"reservado":2,"disponivel":9,"empresa":"Company"}]}`)
	if _, err := WriteStockDetail(ctx, db, "acc-a", 21, fixture, testNow); err != nil {
		t.Fatal(err)
	}
	var saldo float64
	var empresa string
	if err := db.QueryRow(`SELECT saldo FROM stock_totals WHERE account_id='acc-a' AND product_id=21`).Scan(&saldo); err != nil || saldo != 12 {
		t.Fatalf("total: %v %v", saldo, err)
	}
	if err := db.QueryRow(`SELECT empresa FROM stock_balance WHERE account_id='acc-a' AND product_id=21 AND deposit_id=7`).Scan(&empresa); err != nil || empresa != "Company" {
		t.Fatalf("empresa: %s %v", empresa, err)
	}
	if _, err := WriteStockDetail(ctx, db, "acc-b", 22, fixture, testNow); err == nil {
		t.Fatal("accepted mismatched id")
	}
	if count(t, db, `SELECT count(*) FROM stock_totals WHERE account_id='acc-b'`) != 0 {
		t.Fatal("cross-account write")
	}
}
