//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// requireCatalogueRows checks the Olist IDs that one catalogue table holds for
// an account.
func requireCatalogueRows(t *testing.T, pool *pgxpool.Pool, table, account string, want ...int64) {
	t.Helper()
	var got []int64
	if err := pool.QueryRow(t.Context(), `SELECT array_agg(olist_id ORDER BY olist_id) FROM replica.`+table+
		` WHERE account_id=$1`, account).Scan(&got); err != nil || !slices.Equal(got, want) {
		t.Fatalf("%s = %v, want %v (%v)", table, got, want, err)
	}
}

// requireServiceLinks checks that each table has a row that names the service.
func requireServiceLinks(t *testing.T, pool *pgxpool.Pool, account string, id int64, tables ...string) {
	t.Helper()
	for _, table := range tables {
		var rows int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.`+table+` r
 JOIN replica.services s ON (s.account_id,s.id)=(r.account_id,r.service_id)
 WHERE r.account_id=$1 AND s.olist_id=$2 AND r.product_id IS NULL`, account, id).Scan(&rows); err != nil || rows == 0 {
			t.Errorf("%s has %d links to service %d: %v", table, rows, id, err)
		}
	}
}

// The products sync can store a service before the services sync names it. The
// move takes the product row and every link to it.
func TestServiceSyncMovesItsProductRow(t *testing.T) {
	pool := newOrderReplicaPool(t)
	w := childWriters{t: t, pool: pool}
	w.page(w.revision(), "products", `{"id":7,"descricao":"Setup"}`)
	w.page(w.revision(), "products", `{"id":8,"descricao":"Box"}`)
	w.detail(w.revision(), "products", 7, `{"id":7,"descricao":"Setup","anexos":[{"id":1,"url":"https://example.test/a"}]}`)
	w.detail(w.revision(), "products", 8, `{"id":8,"descricao":"Box","kit":[{"produto":{"id":7},"quantidade":1}],"producao":{"produtos":[{"produto":{"id":7},"quantidade":1}]}}`)
	order := `{"id":1,"numeroPedido":1,"itens":[{"produto":{"id":7},"quantidade":1},{"produto":{"id":8},"quantidade":1}]}`
	w.detail(w.revision(), "orders", 1, order)
	w.detail(w.revision(), "quotes", 1, `{"id":1,"itens":[{"produto":{"id":7},"quantidade":1}]}`)
	w.detail(w.revision(), "purchase_orders", 1, `{"id":1,"itens":[{"produto":{"id":7},"quantidade":1}]}`)
	w.detail(w.revision(), "picking_orders", 1, `{"id":1,"itens":[{"produto":{"id":7},"quantidade":1}]}`)
	w.detail(w.revision(), "invoices", 1, `{"id":1,"itens":[{"idItem":5,"idProduto":7,"quantidade":1}]}`)
	w.detail(w.revision(), "price_lists", 1, `{"id":1,"descricao":"List","excecoes":[{"idProduto":7,"preco":1}]}`)
	w.page(w.revision(), replica.StockItems.Name, `{"idProduto":7,"nome":"Setup"}`)

	w.page(w.revision(), replica.Services.Name, `{"id":7,"nome":"Setup","situacao":"ATIVO"}`)
	moved := []string{"invoice_items", "order_items", "picking_order_items", "price_list_exceptions",
		"product_kit_items", "product_manufacturing_items", "purchase_order_items", "quote_items", "stock_items"}
	check := func() {
		t.Helper()
		requireCatalogueRows(t, pool, "products", firstReplicaAccount, 8)
		requireCatalogueRows(t, pool, "services", firstReplicaAccount, 7)
		requireServiceLinks(t, pool, firstReplicaAccount, 7, moved...)
		if n := w.count(`SELECT count(*) FROM replica.product_attachments WHERE account_id=$1`); n != 0 {
			t.Fatalf("a service kept %d product attachments", n)
		}
		if n := w.count(`SELECT count(*) FROM replica.order_items i JOIN replica.products p ON p.id=i.product_id
 WHERE i.account_id=$1 AND p.olist_id=8`); n != 1 {
			t.Fatalf("the product item has %d links", n)
		}
	}
	check()

	// Later product observations of the service write nothing, and an item of
	// type P still names the known service.
	w.page(w.revision(), "products", `{"id":7,"descricao":"Setup again"}`)
	w.detail(w.revision(), "products", 7, `{"id":7,"descricao":"Setup","tags":[{"id":3,"nome":"Tag"}]}`)
	w.detail(w.revision(), "orders", 1, strings.Replace(order, `{"id":7}`, `{"id":7,"tipo":"P"}`, 1))
	check()
	if loaded, err := replica.ReferenceLoaded(t.Context(), pool, firstReplicaAccount,
		replica.Dependency{Resource: replica.Products.Name, ID: 7}); err != nil || !loaded {
		t.Fatalf("a service needs a product detail: loaded %t, %v", loaded, err)
	}
	// The child reads of the product routes have no product row to fill.
	costs, _ := replica.ResourceByName("product_costs")
	w.apply(func(ctx context.Context, tx pgx.Tx) error {
		return costs.Detail.StoreChild(ctx, tx, firstReplicaAccount, 7, 0, w.revision(),
			[]byte(`{"itens":[{"id":9}],"paginacao":{"limit":100,"offset":0,"total":1}}`))
	})
	check()
}

type childWriters struct {
	t    *testing.T
	pool *pgxpool.Pool
}

func (w childWriters) spec(resource string) replica.ResourceSpec {
	w.t.Helper()
	spec, ok := replica.ResourceByName(resource)
	if !ok {
		w.t.Fatalf("unknown resource %s", resource)
	}
	return spec
}

func (w childWriters) apply(apply func(ctx context.Context, tx pgx.Tx) error) {
	w.t.Helper()
	inTx(w.t, w.pool, apply)
}

func (w childWriters) detail(revision int64, resource string, id int64, body string) {
	w.t.Helper()
	store := storeDetail(w.t, resource)
	w.apply(func(ctx context.Context, tx pgx.Tx) error {
		return store(ctx, tx, firstReplicaAccount, id, revision, []byte(body))
	})
}

func (w childWriters) page(revision int64, resource, item string) {
	w.t.Helper()
	spec := w.spec(resource)
	w.apply(func(ctx context.Context, tx pgx.Tx) error {
		return spec.StorePage(ctx, tx, firstReplicaAccount, replica.ListPage{Items: []json.RawMessage{json.RawMessage(item)}}, revision, 0, false)
	})
}

func (w childWriters) revision() int64 {
	w.t.Helper()
	return reserve(w.t, w.pool)
}

func (w childWriters) count(query string) int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(w.t.Context(), query, firstReplicaAccount).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}
