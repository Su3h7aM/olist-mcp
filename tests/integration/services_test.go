//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

// serviceLinkTables are the tables whose rows name a product or a service.
var serviceLinkTables = []string{
	"invoice_items", "order_items", "picking_order_items", "price_list_exceptions", "product_kit_items",
	"product_manufacturing_items", "purchase_order_items", "quote_items", "quote_template_items", "stock_items",
}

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

func TestItemTypeServiceLinksAService(t *testing.T) {
	pool := newOrderReplicaPool(t)
	w := childWriters{t: t, pool: pool}
	w.page(w.revision(), "products", `{"id":7,"descricao":"Setup","tipo":"S"}`)
	w.detail(w.revision(), "orders", 1, `{"id":1,"numeroPedido":1,"itens":[{"produto":{"id":8,"tipo":"P"},"quantidade":1}]}`)
	if n := w.count(`SELECT count(*) FROM replica.products WHERE account_id=$1 AND olist_id=8 AND type IS NOT NULL`); n != 0 {
		t.Fatalf("item type was stored as a product type")
	}
	// The product type S means Simples, so the list row alone adds no service.
	if n := w.count(`SELECT count(*) FROM replica.services WHERE account_id=$1`); n != 0 {
		t.Fatalf("services = %d", n)
	}
	w.detail(w.revision(), "orders", 2, `{"id":2,"numeroPedido":2,"itens":[{"produto":{"id":7,"tipo":"S"},"quantidade":1},{"produto":{"id":9,"tipo":"S","descricao":"Visit"},"quantidade":1}]}`)
	requireCatalogueRows(t, pool, "products", firstReplicaAccount, 8)
	requireCatalogueRows(t, pool, "services", firstReplicaAccount, 7, 9)
	requireServiceLinks(t, pool, firstReplicaAccount, 7, "order_items")
	requireServiceLinks(t, pool, firstReplicaAccount, 9, "order_items")
	if n := w.count(`SELECT count(*) FROM replica.services WHERE account_id=$1 AND olist_id=9 AND name='Visit'`); n != 1 {
		t.Fatalf("the service reference has no name")
	}
	dependencies, err := replica.OrderDependencies([]byte(`{"id":2,"numeroPedido":2,"itens":[{"produto":{"id":9,"tipo":"S"}}]}`))
	if err != nil || len(dependencies) != 0 {
		t.Fatalf("service item dependencies = %v, %v", dependencies, err)
	}
}

func TestServiceComponentsAndPriceListExceptions(t *testing.T) {
	pool := newOrderReplicaPool(t)
	w := childWriters{t: t, pool: pool}
	w.detail(w.revision(), "products", 1, `{"id":1,
 "kit":[{"produto":{"id":7,"tipo":"S"},"quantidade":1}],
 "producao":{"produtos":[{"produto":{"id":8,"tipo":"S"},"quantidade":2}]}}`)
	w.detail(w.revision(), "price_lists", 1, `{"id":1,"descricao":"List","excecoes":[{"idProduto":7,"preco":9}]}`)
	requireCatalogueRows(t, pool, "products", firstReplicaAccount, 1)
	requireCatalogueRows(t, pool, "services", firstReplicaAccount, 7, 8)
	requireServiceLinks(t, pool, firstReplicaAccount, 7, "product_kit_items", "price_list_exceptions")
	requireServiceLinks(t, pool, firstReplicaAccount, 8, "product_manufacturing_items")
}

// The service detail route answers an ordinary product, and a service delete
// can name one. Only the services list adds a service.
func TestServiceDetailAndDeleteAddNoService(t *testing.T) {
	pool := newOrderReplicaPool(t)
	w := childWriters{t: t, pool: pool}
	w.page(w.revision(), "products", `{"id":8,"descricao":"Box"}`)
	w.detail(w.revision(), replica.Services.Name, 8, `{"id":8,"nome":"Box","situacao":"ATIVO"}`)
	services, _ := replica.ResourceByName(replica.Services.Name)
	products, _ := replica.ResourceByName(replica.Products.Name)
	if err := writes.DeleteObservation(t.Context(), pool, firstReplicaAccount, services, 8, 0, w.revision()); err != nil {
		t.Fatal(err)
	}
	if n := w.count(`SELECT count(*) FROM replica.services WHERE account_id=$1`); n != 0 {
		t.Fatalf("services = %d", n)
	}
	requireCatalogueRows(t, pool, "products", firstReplicaAccount, 8)

	// A product delete of a service deletes the service and adds no product.
	w.page(w.revision(), replica.Services.Name, `{"id":7,"nome":"Setup"}`)
	if err := writes.DeleteObservation(t.Context(), pool, firstReplicaAccount, products, 7, 0, w.revision()); err != nil {
		t.Fatal(err)
	}
	requireCatalogueRows(t, pool, "products", firstReplicaAccount, 8)
	if n := w.count(`SELECT count(*) FROM replica.services WHERE account_id=$1 AND olist_id=7 AND deleted_at IS NOT NULL`); n != 1 {
		t.Fatalf("deleted services = %d", n)
	}
}

// Each table that links to products also links to services, except the
// collections that belong to a product record.
func TestCatalogueLinkConstraints(t *testing.T) {
	pool := newOrderReplicaPool(t)
	w := childWriters{t: t, pool: pool}
	rows, err := pool.Query(t.Context(), `SELECT DISTINCT c.relname FROM pg_constraint f JOIN pg_class c ON c.oid=f.conrelid
 WHERE f.contype='f' AND f.confrelid='replica.products'::regclass AND c.relname <> 'products' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	owned := []string{"product_attachments", "product_change_logs", "product_costs", "product_tags", "product_suppliers", "product_manufacturing_stages"}
	if linked := slices.DeleteFunc(tables, func(table string) bool { return slices.Contains(owned, table) }); !slices.Equal(linked, serviceLinkTables) {
		t.Fatalf("tables that link to products = %v, want %v", linked, serviceLinkTables)
	}
	var relations []replica.Relation
	for _, table := range serviceLinkTables {
		relations = append(relations, replica.Relation{SourceTable: table, SourceColumn: "service_id",
			TargetTable: "services", TargetFields: map[string]string{"name": "text"}})
		var checked bool
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_constraint
 WHERE conrelid=('replica.'||$1)::regclass AND contype='c' AND convalidated AND conname=$1||'_product_service_check')`,
			table).Scan(&checked); err != nil || !checked {
			t.Errorf("%s accepts both a product and a service: %v", table, err)
		}
	}
	if err := replica.CheckRelations(t.Context(), pool, relations); err != nil {
		t.Fatal(err)
	}
	w.page(w.revision(), "products", `{"id":8}`)
	w.page(w.revision(), replica.Services.Name, `{"id":7}`)
	w.detail(w.revision(), "orders", 1, `{"id":1,"numeroPedido":1,"itens":[{"produto":{"id":8},"quantidade":1}]}`)
	_, err = pool.Exec(t.Context(), `UPDATE replica.order_items SET service_id=(SELECT id FROM replica.services)`)
	requireReplicaSQLState(t, err, "23514")
	observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		_, err := tx.Exec(ctx, `INSERT INTO replica.services (account_id,olist_id,revision) VALUES ($1,5,$2)`,
			secondReplicaAccount, revision)
		return err
	})
	_, err = pool.Exec(t.Context(), `UPDATE replica.order_items SET product_id=NULL,
 service_id=(SELECT id FROM replica.services WHERE account_id=$1)`, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
}

func TestGatewayReadsProductsAndServices(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	company := companies[0]
	g.authorize(company)
	page := func(items string, total int) string {
		return `{"itens":[` + items + `],"paginacao":{"limit":100,"offset":0,"total":` + strconv.Itoa(total) + `}}`
	}
	const (
		service        = `{"id":7,"sku":"SRV","descricao":"Setup","tipo":"S","situacao":"A"}`
		product        = `{"id":8,"sku":"BOX","descricao":"Box","tipo":"S","situacao":"A","variacoes":[{"id":9,"grade":[{"cor":"Green"}]}]}`
		serviceListed  = `{"id":7,"nome":"Setup","codigo":"SRV","situacao":"ATIVO"}`
		productService = `{"id":8,"nome":"Box","codigo":"BOX","situacao":"ATIVO"}`
	)
	e.olist.reply("/produtos", page(service+","+product, 2))
	e.olist.reply("/produtos/7", service)
	e.olist.reply("/produtos/8", product)
	e.olist.reply("/servicos/7", serviceListed)
	e.olist.reply("/servicos/8", productService)
	read := func(path, name string, calls int) {
		t.Helper()
		before := e.olist.callCount()
		got := g.get(company, path)
		if got.status != http.StatusOK || !strings.Contains(got.body, name) {
			t.Fatalf("%s = %d %s", path, got.status, got.body)
		}
		if used := e.olist.callCount() - before; used != calls {
			t.Fatalf("%s used %d upstream reads, want %d", path, used, calls)
		}
	}
	// Without services, the replica serves the product list.
	read("/produtos", `"SRV"`, 1)
	read("/produtos", `"SRV"`, 0)

	services, _ := replica.ResourceByName(replica.Services.Name)
	listed, err := services.DecodePage([]byte(page(serviceListed, 1)), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	observe(t, e.pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
		return services.StorePage(ctx, tx, e.ids[company], listed, revision, 0, false)
	})

	// A service keeps the product shape on /produtos, from Olist, and does not
	// return to the product table. The list that holds it reads through.
	for range 2 {
		read("/produtos/7", `"sku":"SRV"`, 1)
		read("/produtos", `"SRV"`, 1)
	}
	requireCatalogueRows(t, e.pool, "products", e.ids[company], 8)
	read("/produtos/8", `"BOX"`, 1)
	read("/produtos/8", `"variacoes":[{"id":9,"grade":[{"cor":"Green"}]}]`, 0)
	requireCatalogueRows(t, e.pool, "products", e.ids[company], 8, 9)

	read("/servicos/7", `"codigo":"SRV"`, 1)
	read("/servicos/7", `"codigo":"SRV"`, 0)
	// A product on /servicos is not in the replica, and the read adds no service.
	read("/servicos/8", `"codigo":"BOX"`, 1)
	read("/servicos/8", `"codigo":"BOX"`, 1)
	requireCatalogueRows(t, e.pool, "services", e.ids[company], 7)

	mirror := query.NewMirror(e.pool)
	body, err := mirror.Read(t.Context(), e.ids[company], replica.GetService, 8, url.Values{})
	if err != nil || body != nil {
		t.Fatalf("replica service 8 = %s, %v", body, err)
	}
	body, err = mirror.Read(t.Context(), e.ids[company], replica.GetService, 7, url.Values{})
	var stored struct{ Codigo string }
	if err != nil || json.Unmarshal(body, &stored) != nil || stored.Codigo != "SRV" {
		t.Fatalf("replica service 7 = %s, %v", body, err)
	}
}
