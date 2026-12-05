//go:build integration

package integration

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestCatalogueCodeLinksMigration(t *testing.T) {
	pool := replicaDatabaseBefore(t, "075_catalogue_status_and_payment_form_codes.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, catalogueCodeLinksBefore075); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	for _, table := range []string{"contact_status_codes", "product_status_codes", "service_status_codes", "payment_form_codes"} {
		var unknown []string
		for _, row := range codeLookupRows(t, pool, table) {
			if row.Slug == "unknown_"+row.Code && row.Label == row.Code {
				unknown = append(unknown, row.Code)
			}
		}
		want := map[string][]string{
			"contact_status_codes": {"Q"}, "product_status_codes": {"U"},
			"service_status_codes": {"FUTURO"}, "payment_form_codes": {"98", "99"},
		}[table]
		t.Logf("%s recorded %d unknown codes during the upgrade: %v", table, len(unknown), unknown)
		if !slices.Equal(unknown, want) {
			t.Errorf("%s unknown codes = %v, want %v", table, unknown, want)
		}
	}
	requireNoEmptyStatus(t, pool)

	// Each stored service leaves the product table, and the links of its product
	// row follow it. The service of the other account and the ordinary product
	// keep their rows.
	requireCatalogueRows(t, pool, "products", firstReplicaAccount, 40, 50)
	requireCatalogueRows(t, pool, "products", secondReplicaAccount, 20)
	requireCatalogueRows(t, pool, "services", firstReplicaAccount, 10, 20)
	requireCatalogueRows(t, pool, "services", secondReplicaAccount, 10, 30)
	requireServiceLinks(t, pool, firstReplicaAccount, 10, serviceLinkTables...)
	var ownedRows, listed, productLinks, parents int
	var statuses []string
	var payableForms, receivingForms []int64
	err := pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM replica.product_costs)+(SELECT count(*) FROM replica.product_tags)+
 (SELECT count(*) FROM replica.product_attachments)+(SELECT count(*) FROM replica.product_change_logs),
 (SELECT count(*) FROM replica.list_items WHERE table_name='products'),
 (SELECT count(*) FROM replica.order_items i JOIN replica.products p ON p.id=i.product_id WHERE p.olist_id=40),
 (SELECT count(*) FROM replica.products WHERE parent_product_id IS NOT NULL),
 (SELECT array_agg(status ORDER BY account_id,olist_id) FROM replica.services),
 (SELECT array_agg(payment_form_code ORDER BY olist_id) FROM replica.payables),
 (SELECT array_agg(payment_form_code ORDER BY olist_id) FROM replica.payment_forms WHERE olist_id<>1)`).
		Scan(&ownedRows, &listed, &productLinks, &parents, &statuses, &payableForms, &receivingForms)
	if err != nil || ownedRows != 0 || listed != 1 || productLinks != 1 || parents != 0 ||
		!slices.Equal(statuses, []string{"E", "I", "A", "FUTURO"}) ||
		!slices.Equal(payableForms, []int64{0, 99}) || !slices.Equal(receivingForms, []int64{23, 98}) {
		t.Fatalf("upgrade kept %d product collection rows, %d published products, %d product links and %d parent links, statuses %v, payable forms %v, receiving forms %v: %v",
			ownedRows, listed, productLinks, parents, statuses, payableForms, receivingForms, err)
	}
}

func TestCatalogueMigrationKeepsUnidentifiedServiceUntilSync(t *testing.T) {
	pool := replicaDatabaseBefore(t, "075_catalogue_status_and_payment_form_codes.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.products (account_id,olist_id,raw,revision) VALUES ($1,7,'{"id":7}',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	requireCatalogueRows(t, pool, "products", firstReplicaAccount, 7)
	w := childWriters{t: t, pool: pool}
	w.page(w.revision(), replica.Services.Name, `{"id":7,"nome":"Setup"}`)
	requireCatalogueRows(t, pool, "products", firstReplicaAccount)
	requireCatalogueRows(t, pool, "services", firstReplicaAccount, 7)
}

// Before the upgrade, services 10 and 20 of the first account and service 10 of
// the second account are also products, which the sync stored from /produtos.
// Every kind of row names service 10 of the first account through its product.
const catalogueCodeLinksBefore075 = `
INSERT INTO replica.products (account_id,olist_id,status,raw,revision,list_revision)
 SELECT a.id,v.olist_id,v.status,'{}',2,2
 FROM (VALUES ('first',20,'U'),('first',10,'E'),('second',10,'A'),('first',40,'A'),('first',50,''),('second',20,'A')) v(slug,olist_id,status)
 JOIN accounts a USING (slug);
INSERT INTO replica.services (account_id,olist_id,status,raw,revision)
 SELECT a.id,v.olist_id,v.status,v.raw::jsonb,1
 FROM (VALUES (1,'first',10,NULL,'{"situacao":"EXCLUÍDO"}'), (2,'first',20,'inactive','{}'),
  (3,'second',10,'active','{"situacao":"ATIVO"}'), (4,'second',30,NULL,'{"situacao":"FUTURO"}')) v(position,slug,olist_id,status,raw)
 JOIN accounts a USING (slug) ORDER BY v.position;
INSERT INTO replica.list_items (account_id,table_name,olist_id,list_item,list_revision)
 SELECT account_id,'products',olist_id,'{}',2 FROM replica.products
 WHERE olist_id IN (10,40) AND account_id=(SELECT id FROM accounts WHERE slug='first');
UPDATE replica.products c SET parent_product_id=p.id FROM replica.products p
 WHERE c.account_id=p.account_id AND c.olist_id=50 AND p.olist_id=10 AND p.account_id=(SELECT id FROM accounts WHERE slug='first');

DO $$
DECLARE
    account uuid := (SELECT id FROM accounts WHERE slug = 'first');
    service bigint := (SELECT id FROM replica.products WHERE account_id = account AND olist_id = 10);
    other bigint := (SELECT id FROM replica.products WHERE account_id = account AND olist_id = 40);
    parent bigint;
    variant bigint;
    tag bigint;
BEGIN
    INSERT INTO replica.orders (account_id,olist_id,raw,revision) VALUES (account,2,'{}',1) RETURNING id INTO parent;
    INSERT INTO replica.order_items (account_id,order_id,product_id,ordinal,raw,revision)
        VALUES (account,parent,service,0,'{}',1), (account,parent,other,1,'{}',1);
    INSERT INTO replica.invoices (account_id,olist_id,raw,revision) VALUES (account,1,'{}',1) RETURNING id INTO parent;
    INSERT INTO replica.invoice_items (account_id,invoice_id,product_id,ordinal,raw,revision) VALUES (account,parent,service,0,'{}',1);
    INSERT INTO replica.quotes (account_id,olist_id,raw,revision) VALUES (account,1,'{}',1) RETURNING id INTO parent;
    INSERT INTO replica.quote_items (account_id,quote_id,product_id,ordinal,raw,revision) VALUES (account,parent,service,0,'{}',1);
    INSERT INTO replica.quote_templates (account_id,olist_id,raw,revision) VALUES (account,1,'{}',1) RETURNING id INTO parent;
    INSERT INTO replica.quote_template_items (account_id,quote_template_id,product_id,ordinal,raw,revision) VALUES (account,parent,service,0,'{}',1);
    INSERT INTO replica.purchase_orders (account_id,olist_id,raw,revision) VALUES (account,1,'{}',1) RETURNING id INTO parent;
    INSERT INTO replica.purchase_order_items (account_id,purchase_order_id,product_id,ordinal,raw,revision) VALUES (account,parent,service,0,'{}',1);
    INSERT INTO replica.picking_orders (account_id,olist_id,raw,revision) VALUES (account,1,'{}',1) RETURNING id INTO parent;
    INSERT INTO replica.picking_order_items (account_id,picking_order_id,product_id,ordinal,raw,revision) VALUES (account,parent,service,0,'{}',1);
    INSERT INTO replica.price_lists (account_id,olist_id,raw,revision) VALUES (account,1,'{}',1) RETURNING id INTO parent;
    INSERT INTO replica.price_list_exceptions (account_id,price_list_id,product_id,ordinal,raw,revision) VALUES (account,parent,service,0,'{}',1);
    INSERT INTO replica.product_kit_items (account_id,parent_product_id,product_id,ordinal,raw,revision)
        VALUES (account,other,service,0,'{}',1), (account,service,other,0,'{}',1);
    INSERT INTO replica.product_manufacturing (account_id,parent_product_id,product_id,ordinal,raw,revision) VALUES (account,other,service,0,'{}',1);
    INSERT INTO replica.stock_items (account_id,olist_id,product_id,raw,revision) VALUES (account,10,service,'{}',1) RETURNING id INTO parent;
    INSERT INTO replica.stock_movement_logs (account_id,olist_id,stock_item_id,product_id,raw,revision) VALUES (account,1,parent,service,'{}',1);
    INSERT INTO replica.product_variants (account_id,olist_id,product_id,raw,revision) VALUES (account,1,service,'{}',1) RETURNING id INTO variant;
    INSERT INTO replica.product_variant_costs (account_id,olist_id,product_variant_id,raw,revision) VALUES (account,1,variant,'{}',1);
    INSERT INTO replica.product_costs (account_id,olist_id,product_id,raw,revision) VALUES (account,1,service,'{}',1);
    INSERT INTO replica.tags (account_id,olist_id,raw,revision) VALUES (account,1,'{}',1) RETURNING id INTO tag;
    INSERT INTO replica.product_tags (account_id,product_id,ordinal,tag_id,raw,revision) VALUES (account,service,0,tag,'{}',1);
    INSERT INTO replica.product_attachments (account_id,olist_id,product_id,raw,revision) VALUES (account,1,service,'{}',1);
    INSERT INTO replica.product_change_logs (account_id,olist_id,product_id,raw,revision) VALUES (account,1,service,'{}',1);
END $$;

INSERT INTO replica.contacts (account_id,olist_id,status,raw,revision)
 SELECT a.id,v.olist_id,v.status,'{}',1 FROM accounts a CROSS JOIN (VALUES (1,'E'),(2,'Q'),(3,'')) v(olist_id,status) WHERE a.slug='first';
INSERT INTO replica.receiving_methods (account_id,olist_id,name,raw,revision)
 SELECT a.id,v.olist_id,v.name,v.raw::jsonb,1
 FROM accounts a CROSS JOIN (VALUES (1,'Múltiplas','{"id":1}'),(2,'Link','{"forma":23}'),(3,'Unknown','{"forma":"98"}')) v(olist_id,name,raw)
 WHERE a.slug='first';
INSERT INTO replica.payables (account_id,olist_id,payment_form_code,raw,detail,revision)
 SELECT a.id,v.olist_id,v.code,v.body::jsonb,v.body::jsonb,1 FROM accounts a
 CROSS JOIN (VALUES (1,NULL,'{"formaPagamento":{"id":0}}'),(2,99,'{"formaPagamento":{"id":99}}')) v(olist_id,code,body) WHERE a.slug='first';`

// An empty upstream status is no status. It must not own a lookup row.
func requireNoEmptyStatus(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var rows int
	if err := pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM replica.contact_status_codes WHERE code='')+
 (SELECT count(*) FROM replica.product_status_codes WHERE code='')+
 (SELECT count(*) FROM replica.contacts WHERE status='')+
 (SELECT count(*) FROM replica.products WHERE status='')`).Scan(&rows); err != nil || rows != 0 {
		t.Errorf("empty status stored in %d rows: %v", rows, err)
	}
}

func TestEmptyCatalogueStatusIsNoStatus(t *testing.T) {
	pool := newOrderReplicaPool(t)
	for _, resource := range []string{"contacts", "products"} {
		spec, ok := replica.ResourceByName(resource)
		if !ok {
			t.Fatalf("%s are missing from the registry", resource)
		}
		page, err := spec.DecodePage([]byte(`{"itens":[{"id":8,"situacao":""}],"paginacao":{"limit":100,"offset":0,"total":1}}`), 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		detail := storeDetail(t, resource)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
			return spec.StorePage(ctx, tx, firstReplicaAccount, page, rev, 0, false)
		})
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, rev int64) error {
			return detail(ctx, tx, firstReplicaAccount, 9, rev, []byte(`{"id":9,"situacao":""}`))
		})
	}
	requireNoEmptyStatus(t, pool)
}

// The services list sends words for the status, and an order keeps its links to
// a deleted contact and to the multiple-method receiving constant.
func TestServiceStatusWordsAndOrderCodeLinks(t *testing.T) {
	pool := newOrderReplicaPool(t)
	w := childWriters{t: t, pool: pool}
	for _, record := range []struct{ word, code string }{
		{"ATIVO", "A"}, {"INATIVO", "I"}, {"EXCLUÍDO", "E"}, {"EXCLUIDO", "E"}, {"A", "A"},
	} {
		w.page(w.revision(), replica.Services.Name, fmt.Sprintf(`{"id":7,"nome":"Service","situacao":%q}`, record.word))
		var status string
		if err := pool.QueryRow(t.Context(), `SELECT status FROM replica.services WHERE account_id=$1 AND olist_id=7`,
			firstReplicaAccount).Scan(&status); err != nil || status != record.code {
			t.Fatalf("service status %s = %q, %v", record.word, status, err)
		}
	}
	w.detail(w.revision(), "orders", 11, `{"id":11,"numeroPedido":1,"cliente":{"id":4},"itens":[],"pagamento":{"formaRecebimento":{"id":1,"nome":"Múltiplas"}}}`)
	w.detail(w.revision(), "contacts", 4, `{"id":4,"situacao":"E"}`)
	if n := w.count(`SELECT count(*) FROM replica.orders o
 JOIN replica.contacts c ON (c.account_id,c.id)=(o.account_id,o.customer_id)
 JOIN replica.payment_forms m ON (m.account_id,m.id)=(o.account_id,o.payment_form_id)
 WHERE o.account_id=$1 AND o.olist_id=11 AND c.status='E' AND c.deleted_at IS NULL
 AND m.olist_id=1 AND m.name='Múltiplas' AND m.payment_form_code IS NULL AND m.list_revision IS NULL`); n != 1 {
		t.Fatalf("the order retained %d contact and multiple-method links", n)
	}
}
