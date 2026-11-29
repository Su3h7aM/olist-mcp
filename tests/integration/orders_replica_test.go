//go:build integration

package integration

import (
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func newOrderReplicaPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, createDatabase(t, ctx, dsn))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	return pool
}

func TestOrderReplicaObservations(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	const list = `{"itens":[{"id":42,"numeroPedido":11,"situacao":3,"valor":"12.34","cliente":{"id":7,"nome":"Listed"}}],"paginacao":{"limit":100,"offset":0,"total":1}}`
	page, err := replica.DecodeOrderPage([]byte(list), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	reserve := func() int64 {
		t.Helper()
		revision, err := replica.ReserveOrderRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	old := reserve()
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		revision := reserve()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return replica.StoreOrderPage(ctx, tx, account, page, revision, revision, false)
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, record := range []struct {
		account, body string
		rev           int64
	}{
		{firstReplicaAccount, `{"id":42,"numeroPedido":11,"cliente":{"id":7,"nome":"First"},"itens":[{"produto":{"id":3,"sku":"first-sku"},"quantidade":1.5,"valorUnitario":10}]}`, reserve()},
		{secondReplicaAccount, `{"id":42,"numeroPedido":11,"cliente":{"id":7,"nome":"Second"},"itens":[{"produto":{"id":3,"sku":"second-sku"},"quantidade":2,"valorUnitario":10}]}`, reserve()},
		{firstReplicaAccount, `{"id":42,"numeroPedido":11,"itens":[{"quantidade":9}]}`, old},
	} {
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return replica.StoreOrderDetail(ctx, tx, record.account, 42, record.rev, []byte(record.body))
		}); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT c.name,pr.sku,i.quantity::text
 FROM replica.orders p JOIN replica.contacts c ON p.customer_id=c.id
 JOIN replica.order_items i ON i.order_id=p.id JOIN replica.products pr ON i.product_id=pr.id
 WHERE p.olist_id=42`)
	if err != nil {
		t.Fatal(err)
	}
	type result struct{ Name, SKU, Quantity string }
	got, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[result])
	if err != nil || got != (result{"First", "first-sku", "1.5"}) {
		t.Fatalf("order join = %+v, %v", got, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE replica.order_items SET product_id=(SELECT id FROM replica.products WHERE account_id=$2) WHERE account_id=$1`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23514")
	tx, err = replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var body []byte
	if err := tx.QueryRow(ctx, "SELECT raw FROM replica.orders WHERE olist_id=42").Scan(&body); errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("expected the order row")
	} else {
		requireReplicaSQLState(t, err, "42501")
	}
}
