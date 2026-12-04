//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// orderReferences returns the Olist IDs that one stored order refers to,
// through the surrogate keys of the same account.
func orderReferences(t *testing.T, pool *pgxpool.Pool, account string, order int64) (customer *int64, products []int64) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `SELECT c.olist_id FROM replica.orders o
 LEFT JOIN replica.contacts c ON c.id=o.customer_id AND c.account_id=o.account_id
 WHERE o.account_id=$1 AND o.olist_id=$2`, account, order).Scan(&customer); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(t.Context(), `SELECT p.olist_id FROM replica.order_items i
 JOIN replica.orders o ON o.id=i.order_id
 JOIN replica.products p ON p.id=i.product_id AND p.account_id=o.account_id
 WHERE o.account_id=$1 AND o.olist_id=$2 AND i.deleted_at IS NULL ORDER BY i.ordinal`, account, order)
	if err != nil {
		t.Fatal(err)
	}
	if products, err = pgx.CollectRows(rows, pgx.RowTo[int64]); err != nil {
		t.Fatal(err)
	}
	return customer, products
}

func assertOrderReferences(t *testing.T, pool *pgxpool.Pool, account string, order, customer int64, products ...int64) {
	t.Helper()
	got, items := orderReferences(t, pool, account, order)
	if got == nil || *got != customer || !slices.Equal(items, products) {
		t.Fatalf("order %d refers to customer %v and products %v, want %d and %v", order, got, items, customer, products)
	}
}

func TestSyntheticReferenceKeys(t *testing.T) {
	e := newEnv(t, nil)
	first, second := companies[0], companies[1]
	seedOrderReplica(t, e, first, 100, "North")
	seedOrderReplica(t, e, second, 200, "South")
	// The same Olist IDs resolve to the rows of their own account.
	for _, company := range companies[:2] {
		assertOrderReferences(t, e.pool, e.ids[company], 42, 7, 3, 3)
		if customer, products := orderReferences(t, e.pool, e.ids[company], 43); customer != nil || len(products) != 0 {
			t.Fatalf("an order without references got customer %v and products %v", customer, products)
		}
	}
	// A tombstoned target keeps its identity for a later write of the order.
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.contacts SET deleted_at=now(), detail_pending=true WHERE account_id=$1 AND olist_id=7`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	storeReferenceOrder(t, e.pool, e.ids[first], 42)
	assertOrderReferences(t, e.pool, e.ids[first], 42, 7, 3, 3)
	var contacts int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.contacts WHERE account_id=$1 AND olist_id=7`, e.ids[first]).Scan(&contacts); err != nil || contacts != 1 {
		t.Fatalf("contacts with the referenced ID = %d, %v", contacts, err)
	}
}

func TestSyntheticReferenceKeysWindow(t *testing.T) {
	e := newEnv(t, nil)
	account := e.ids[companies[0]]
	seedOrderReplica(t, e, companies[0], 100, "North")
	ctx := t.Context()
	spec, _ := replica.ResourceByName(replica.Orders.Name)
	now := time.Now()
	window := replica.MonthWindow("created_at", now)
	day := window.Start.Format(time.DateOnly)
	run, err := replica.ReserveRevision(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := replica.ReserveRevision(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	// Only the window knows this order, so only its writers can set the references.
	const order = 99
	page := replica.ListPage{Items: []json.RawMessage{fmt.Appendf(nil, `{"id":%d,"numeroPedido":100,"situacao":3,"dataCriacao":%q,"cliente":{"id":7}}`, order, day)}}
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		if err := spec.EnsureWindow(ctx, tx, account, window); err != nil {
			return err
		}
		if err := spec.StoreWindowPage(ctx, tx, account, window, page, run, rev, 0); err != nil {
			return err
		}
		return spec.CompleteWindow(ctx, tx, account, window, run, now, now)
	}); err != nil {
		t.Fatal(err)
	}
	if customer, _ := orderReferences(t, e.pool, account, order); customer == nil || *customer != 7 {
		t.Fatalf("window list customer = %v", customer)
	}
	storeReferenceOrder(t, e.pool, account, order)
	assertOrderReferences(t, e.pool, account, order, 7, 3, 3)
}

// storeReferenceOrder stores an order detail with a customer and two items of
// one product.
func storeReferenceOrder(t *testing.T, pool *pgxpool.Pool, account string, order int64) {
	t.Helper()
	ctx := t.Context()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		revision, err := replica.ReserveOrderRevision(ctx, tx)
		if err != nil {
			return err
		}
		return replica.StoreOrderDetail(ctx, tx, account, order, revision, fmt.Appendf(nil,
			`{"id":%d,"numeroPedido":100,"situacao":3,"cliente":{"id":7},"itens":[{"produto":{"id":3},"quantidade":2},{"produto":{"id":3},"quantidade":3}]}`, order))
	}); err != nil {
		t.Fatal(err)
	}
}
