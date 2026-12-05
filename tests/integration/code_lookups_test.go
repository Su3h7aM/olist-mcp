//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func codeLookupTables() []string {
	var tables []string
	for _, lookup := range replica.CodeLookups() {
		tables = append(tables, lookup.Table)
	}
	return tables
}

func codeLookupRows(t *testing.T, pool *pgxpool.Pool, table string) []replica.LookupCode {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT code::text,slug,label_pt_br FROM `+pgx.Identifier{"replica", table}.Sanitize()+` ORDER BY code::text COLLATE "C"`)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := pgx.CollectRows(rows, pgx.RowToStructByPos[replica.LookupCode])
	if err != nil {
		t.Fatal(err)
	}
	return codes
}

// The seed of the migrations must equal the Go vocabulary, and each column that
// the registry declares must have its foreign key and recording trigger.
func TestCodeLookupSeedAndReferences(t *testing.T) {
	ctx := t.Context()
	pool := openMigratedPool(t, ctx)
	for _, lookup := range replica.CodeLookups() {
		if got, want := codeLookupRows(t, pool, lookup.Table), lookup.Codes(); !slices.Equal(got, want) {
			t.Errorf("%s seed = %+v, vocabulary = %+v", lookup.Table, got, want)
		}
	}
	type reference struct{ table, column string }
	declared := make(map[string]reference)
	for _, spec := range replica.Registry() {
		enums := spec.ReadEnums()
		for column, table := range spec.CodeColumns() {
			target := "code"
			if enums[column].Slug {
				target = "slug"
			}
			declared[spec.TableName()+"."+column] = reference{table, target}
		}
	}
	rows, err := pool.Query(ctx, `
SELECT child.relname || '.' || a.attname, parent.relname, target.attname,
 EXISTS (SELECT FROM pg_trigger tg WHERE tg.tgrelid = child.oid AND tg.tgname = 'record_code_' || a.attname AND tg.tgenabled = 'O')
FROM pg_constraint fk
JOIN pg_class child ON child.oid = fk.conrelid
JOIN pg_class parent ON parent.oid = fk.confrelid AND parent.relnamespace = 'replica'::regnamespace
JOIN pg_attribute a ON a.attrelid = child.oid AND a.attnum = fk.conkey[1]
JOIN pg_attribute target ON target.attrelid = parent.oid AND target.attnum = fk.confkey[1]
WHERE fk.contype = 'f' AND fk.convalidated AND parent.relname = ANY($1)`, codeLookupTables())
	if err != nil {
		t.Fatal(err)
	}
	enforced := make(map[string]reference)
	var column, table, target string
	var recorded bool
	if _, err := pgx.ForEachRow(rows, []any{&column, &table, &target, &recorded}, func() error {
		enforced[column] = reference{table, target}
		if !recorded {
			t.Errorf("%s has no recording trigger", column)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(declared, enforced) {
		t.Errorf("registry code columns = %v, foreign keys = %v", declared, enforced)
	}
}

func TestCodeLookupsAcceptUnreviewedCodes(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	list := func(resource, item string) {
		t.Helper()
		spec, ok := replica.ResourceByName(resource)
		if !ok {
			t.Fatalf("unknown resource %s", resource)
		}
		page, err := spec.DecodePage([]byte(`{"itens":[`+item+`],"paginacao":{"limit":100,"offset":0,"total":1}}`), 100, 0)
		if err != nil {
			t.Fatal(err)
		}
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return spec.StorePage(ctx, tx, firstReplicaAccount, page, revision, 0, false)
		})
	}
	detail := func(resource string, id int64, body string) {
		t.Helper()
		store := storeDetail(t, resource)
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, id, revision, json.RawMessage(body))
		})
	}
	value := func(query, want string) {
		t.Helper()
		var got string
		if err := pool.QueryRow(ctx, "SELECT COALESCE(("+query+")::text,'NULL')").Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s = %s, want %s", query, got, want)
		}
	}
	recorded := func(table string, code, slug, label string) {
		t.Helper()
		if !slices.Contains(codeLookupRows(t, pool, table), replica.LookupCode{Code: code, Slug: slug, Label: label}) {
			t.Errorf("%s did not record code %s", table, code)
		}
	}

	// Repeat delivery must find the row that the first one recorded.
	for range 2 {
		list(replica.Orders.Name, `{"id":1,"numeroPedido":1,"situacao":91}`)
		list(replica.Contacts.Name, `{"id":21,"situacao":"X"}`)
		list(replica.Products.Name, `{"id":22,"tipo":"Z","situacao":"Y"}`)
		list("services", `{"id":23,"situacao":"FUTURO"}`)
		list("sellers", `{"id":26,"situacao":"X"}`)
		list("payment_forms", `{"id":24,"forma":"102"}`)
		detail(replica.Payables.Name, 25, `{"id":25,"formaPagamento":{"id":101}}`)
		list("invoices", `{"id":2,"situacao":"92"}`)
		list("purchase_orders", `{"id":3,"situacao":93}`)
		list("service_orders", `{"id":4,"situacao":"94"}`)
		list("picking_orders", `{"id":5,"situacao":"95","venda":{"id":1,"situacao":96},"notaFiscal":{"id":2,"situacao":97}}`)
		detail("picking_orders", 5, `{"id":5,"situacao":"95","situacaoCheckout":98,"itens":[]}`)
		detail("shipments", 6, `{"id":6,"expedicoes":[{"id":7,"venda":{"id":8,"situacao":99},"notaFiscal":{"id":9,"situacao":100}}]}`)
	}

	value("SELECT status FROM replica.contacts WHERE olist_id=21", "X")
	recorded("contact_status_codes", "X", "unknown_X", "X")
	value("SELECT status FROM replica.products WHERE olist_id=22", "Y")
	recorded("product_status_codes", "Y", "unknown_Y", "Y")
	value("SELECT type FROM replica.products WHERE olist_id=22", "Z")
	recorded("product_type_codes", "Z", "unknown_Z", "Z")
	value("SELECT status FROM replica.sellers WHERE olist_id=26", "X")
	value("SELECT status FROM replica.services WHERE olist_id=23", "FUTURO")
	recorded("service_status_codes", "FUTURO", "unknown_FUTURO", "FUTURO")
	value("SELECT payment_form_code FROM replica.payables WHERE olist_id=25", "101")
	recorded("payment_form_codes", "101", "unknown_101", "101")
	value("SELECT payment_form_code FROM replica.payment_forms WHERE olist_id=24", "102")
	recorded("payment_form_codes", "102", "unknown_102", "102")

	detail(replica.Payables.Name, 25, `{"id":25,"formaPagamento":{"id":0}}`)
	detail(replica.Payables.Name, 25, `{"id":25}`)
	value("SELECT payment_form_code FROM replica.payables WHERE olist_id=25", "0")
	detail(replica.Payables.Name, 25, `{"id":25,"formaPagamento":null}`)
	value("SELECT payment_form_code FROM replica.payables WHERE olist_id=25", "NULL")

	value("SELECT status FROM replica.orders WHERE olist_id=1", "91")
	recorded("order_status_codes", "91", "unknown_91", "91")
	value("SELECT status FROM replica.invoices WHERE olist_id=2", "92")
	recorded("invoice_status_codes", "92", "unknown_92", "92")
	value("SELECT status FROM replica.purchase_orders WHERE olist_id=3", "93")
	recorded("purchase_order_status_codes", "93", "unknown_93", "93")
	value("SELECT status FROM replica.service_orders WHERE olist_id=4", "94")
	recorded("service_order_status_codes", "94", "unknown_94", "94")
	value("SELECT status FROM replica.picking_orders WHERE olist_id=5", "95")
	recorded("picking_status_codes", "95", "unknown_95", "95")
	value("SELECT order_status FROM replica.picking_orders WHERE olist_id=5", "96")
	recorded("order_status_codes", "96", "unknown_96", "96")
	value("SELECT invoice_status FROM replica.picking_orders WHERE olist_id=5", "97")
	recorded("invoice_status_codes", "97", "unknown_97", "97")
	value("SELECT checkout_status FROM replica.picking_orders WHERE olist_id=5", "98")
	recorded("picking_checkout_status_codes", "98", "unknown_98", "98")
	value("SELECT sale_status FROM replica.shipment_packages WHERE olist_id=7", "99")
	recorded("order_status_codes", "99", "unknown_99", "99")
	value("SELECT invoice_status FROM replica.shipment_packages WHERE olist_id=7", "100")
	recorded("invoice_status_codes", "100", "unknown_100", "100")

	list("invoices", `{"id":13,"situacao":-9223372036854775808}`)
	value("SELECT status FROM replica.invoices WHERE olist_id=13", "-9223372036854775808")
	recorded("invoice_status_codes", "-9223372036854775808", "unknown_-9223372036854775808", "-9223372036854775808")

	// A value that cannot own a lookup row stays in raw only.
	for id, status := range map[string]string{"10": `"future"`, "11": `"06"`, "12": `9223372036854775808`} {
		list("invoices", `{"id":`+id+`,"situacao":`+status+`}`)
		value("SELECT status FROM replica.invoices WHERE olist_id="+id, "NULL")
	}

	// The foreign keys hold for every other value and for referenced rows.
	_, err := pool.Exec(ctx, "UPDATE replica.invoices SET status='unreviewed' WHERE olist_id=2")
	requireReplicaSQLState(t, err, "22P02")
	_, err = pool.Exec(ctx, "DELETE FROM replica.invoice_status_codes WHERE code=92")
	requireReplicaSQLState(t, err, "23503")
	_, err = pool.Exec(ctx, "DELETE FROM replica.order_status_codes WHERE code=91")
	requireReplicaSQLState(t, err, "23503")

	// A later seed names a recorded code without rewriting the rows.
	if _, err := pool.Exec(ctx, `INSERT INTO replica.invoice_status_codes (code,slug,label_pt_br) VALUES (92,'reviewed','Reviewed')
 ON CONFLICT (code) DO UPDATE SET slug=excluded.slug,label_pt_br=excluded.label_pt_br`); err != nil {
		t.Fatal(err)
	}
	value("SELECT status FROM replica.invoices WHERE olist_id=2", "92")

	// SQL readers can join the labels and cannot change them.
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE gateway_replica_reader"); err != nil {
			return err
		}
		var label string
		return tx.QueryRow(ctx, "SELECT label_pt_br FROM replica.order_status_codes WHERE code=0").Scan(&label)
	}); err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE gateway_replica_reader"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM replica.picking_status_codes")
		return err
	})
	requireReplicaSQLState(t, err, "42501")
}

func TestCodeLookupMigrationKeepsStoredOrderCodes(t *testing.T) {
	pool := replicaDatabaseBefore(t, "065_code_lookups.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, "INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')", firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.orders (account_id,olist_id,status,raw,revision)
 VALUES ($1,1,3,'{}',1),($1,2,77,'{}',1),($1,3,NULL,'{}',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	codes := codeLookupRows(t, pool, "order_status_codes")
	if !slices.Contains(codes, replica.LookupCode{Code: "77", Slug: "unknown_77", Label: "77"}) {
		t.Fatalf("stored code 77 is not in the lookup: %+v", codes)
	}
}

func TestCodeDomainsUpgradeFrom078(t *testing.T) {
	pool := replicaDatabaseBefore(t, "079_replica_code_domains.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
INSERT INTO replica.invoices (account_id,olist_id,status,type,purpose,tax_regime,customer_person_type,origin_type,origin_type_raw,raw,revision)
SELECT id,1,'authorized','outgoing','nfe_normal','simples_nacional','individual',NULL,'future','{"test":true}'::jsonb,1 FROM accounts
UNION ALL SELECT id,2,'unknown_123456789012345678',NULL,NULL,NULL,NULL,NULL,NULL,'{}',1 FROM accounts
UNION ALL SELECT id,3,NULL,NULL,NULL,NULL,NULL,NULL,NULL,'{}',1 FROM accounts;
INSERT INTO replica.purchase_orders (account_id,olist_id,status,freight_payer,raw,revision)
SELECT id,1,'open','sender','{}',1 FROM accounts;
INSERT INTO replica.service_orders (account_id,olist_id,status,raw,revision)
SELECT id,1,'completed','{}',1 FROM accounts;
INSERT INTO replica.picking_orders (account_id,olist_id,status,checkout_status,order_status,invoice_status,raw,revision)
SELECT id,1,'picked','checkout_blocked','approved','issued','{}',1 FROM accounts;
INSERT INTO replica.shipments (account_id,olist_id,raw,revision)
SELECT id,1,'{}',1 FROM accounts;
INSERT INTO replica.shipment_packages (account_id,olist_id,shipment_id,sale_status,invoice_status,packaging_type,raw,revision)
SELECT account_id,1,id,'delivered','authorized','box','{}',1 FROM replica.shipments;
INSERT INTO replica.users (account_id,olist_id,type,raw,revision)
SELECT id,1,'standard_user','{}',1 FROM accounts;
INSERT INTO replica.sellers (account_id,olist_id,list_item,raw,revision)
SELECT id,1,'{"situacao":"X"}','{}',1 FROM accounts;
INSERT INTO replica.quotes (account_id,olist_id,status,list_item,list_revision,raw,revision)
SELECT id,1,'model','{"situacao":"model"}'::jsonb,2,'{"situacao":"Modelo"}'::jsonb,2 FROM accounts
UNION ALL SELECT id,2,'model','{"situacao":"model"}',1,'{"situacao":"Modelo"}',2 FROM accounts;`); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ query, want string }{
		{`SELECT string_agg(COALESCE(status::text,'NULL'),',' ORDER BY olist_id) FROM replica.invoices`, "6,123456789012345678,NULL"},
		{`SELECT concat_ws(',',i.type,i.purpose,i.tax_regime,i.customer_person_type,i.origin_type,i.raw->>'test',c.label_pt_br)
 FROM replica.invoices i JOIN replica.invoice_status_codes c ON c.code=i.status WHERE i.olist_id=1`, "S,1,1,F,future,true,Autorizada"},
		{`SELECT concat_ws(',',status,freight_payer) FROM replica.purchase_orders`, "0,R"},
		{`SELECT status FROM replica.service_orders`, "3"},
		{`SELECT concat_ws(',',status,checkout_status,order_status,invoice_status) FROM replica.picking_orders`, "2,2,3,2"},
		{`SELECT concat_ws(',',sale_status,invoice_status,packaging_type) FROM replica.shipment_packages`, "6,6,2"},
		{`SELECT u.type || ':' || c.slug FROM replica.users u JOIN replica.user_type_codes c ON c.code=u.type`, ":standard_user"},
		{`SELECT s.status || ':' || c.label_pt_br FROM replica.sellers s JOIN replica.contact_status_codes c ON c.code=s.status`, "X:X"},
		{`SELECT string_agg(status,',' ORDER BY olist_id) FROM replica.quotes`, "model,Modelo"},
	} {
		var got string
		if err := pool.QueryRow(ctx, test.query).Scan(&got); err != nil || got != test.want {
			t.Errorf("%s = %q, want %q: %v", test.query, got, test.want, err)
		}
	}
}
