//go:build integration

package integration

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const replicaNamingMigration = "082_standardize_replica_naming.sql"

func TestReplicaNamingUpgradeFrom081(t *testing.T) {
	pool := replicaDatabaseBefore(t, replicaNamingMigration)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, replicaNamingBefore082); err != nil {
		t.Fatal(err)
	}
	filesBefore, rowsBefore := replicaSnapshot(t, pool)
	var changeTable uint32
	if err := pool.QueryRow(ctx, `SELECT 'replica.change_count'::regclass::oid`).Scan(&changeTable); err != nil {
		t.Fatal(err)
	}
	const manufacturing = "product_manufacturing_items"
	const oldManufacturing = "product_manufacturing"
	manufacturingChanges := namingChangeCount(t, pool, oldManufacturing)
	if manufacturingChanges != 1 {
		t.Fatalf("manufacturing changes before upgrade = %d, want 1", manufacturingChanges)
	}
	columnsBefore := namingColumns(t, pool)
	for _, rename := range namingRenames {
		for pair := range strings.FieldsSeq(rename.columns) {
			old, new, _ := strings.Cut(pair, "/")
			column, exists := columnsBefore[namingColumnKey{rename.table, old}]
			if !exists || !column.reader {
				t.Fatalf("reader cannot select %s.%s before upgrade", rename.table, old)
			}
			delete(columnsBefore, namingColumnKey{rename.table, old})
			columnsBefore[namingColumnKey{rename.table, new}] = column
		}
	}
	for column, attributes := range columnsBefore {
		if column.table == oldManufacturing {
			delete(columnsBefore, column)
			columnsBefore[namingColumnKey{manufacturing, column.name}] = attributes
		}
	}

	applyReplicaMigration(t, pool, replicaNamingMigration)
	filesAfter, rowsAfter := replicaSnapshot(t, pool)
	delete(rowsBefore, changeTable)
	delete(rowsAfter, changeTable)
	if !maps.Equal(filesBefore, filesAfter) || !maps.Equal(rowsBefore, rowsAfter) {
		t.Error("upgrade changed the physical storage or row values of a replica table, index, or sequence")
	}
	columnsAfter := namingColumns(t, pool)
	for key, want := range columnsBefore {
		if got, ok := columnsAfter[key]; !ok || got != want {
			t.Errorf("%s.%s attributes = %+v, want %+v", key.table, key.name, got, want)
		}
	}
	for key := range columnsAfter {
		if _, ok := columnsBefore[key]; !ok {
			t.Errorf("unexpected column %s.%s", key.table, key.name)
		}
	}
	assertReplicaNamingObjects(t, pool)

	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, table := range []string{"orders", "crm_stages", "revenue_expense_categories", "quotes", "quote_templates",
		"service_orders", manufacturing, "contact_type_memberships"} {
		var count int
		sql := `SELECT count(account_id) FROM ` + pgx.Identifier{"replica", table}.Sanitize()
		if err := tx.QueryRow(ctx, sql).Scan(&count); err != nil || count != 1 {
			t.Errorf("%s: visible rows = %d, want 1: %v", table, count, err)
		}
	}
	var freight, saleFreight string
	if err := tx.QueryRow(ctx, `SELECT freight_amount::text, sale_freight_amount::text FROM replica.purchase_orders`).Scan(&freight, &saleFreight); err != nil || freight != "3.25" || saleFreight != "9.50" {
		t.Errorf("freight amounts = %s and %s, want 3.25 and 9.50: %v", freight, saleFreight, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	if got := namingChangeCount(t, pool, manufacturing); got != manufacturingChanges {
		t.Errorf("manufacturing count after rename = %d, want %d", got, manufacturingChanges)
	}
	if got := namingChangeCount(t, pool, oldManufacturing); got != 0 {
		t.Errorf("old manufacturing count = %d, want 0", got)
	}
	_, err = pool.Exec(ctx, `UPDATE replica.orders o SET contact_id=c.id FROM replica.contacts c WHERE o.account_id=$1 AND c.account_id=$2`, firstReplicaAccount, secondReplicaAccount)
	if fk := requireReplicaSQLState(t, err, "23503"); fk.ConstraintName != "orders_contact_id_fkey" {
		t.Errorf("cross-account order reference failed on %s", fk.ConstraintName)
	}
	orderChanges := namingChangeCount(t, pool, "orders")
	if _, err := pool.Exec(ctx, `UPDATE replica.orders SET total_amount=45 WHERE account_id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if got := namingChangeCount(t, pool, "orders"); got != orderChanges+1 {
		t.Errorf("order count after total update = %d, want %d", got, orderChanges+1)
	}
	if _, err := pool.Exec(ctx, `UPDATE replica.products SET deleted_at=now(), revision=2 WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	var retired bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.product_manufacturing_items WHERE account_id=$1`, firstReplicaAccount).Scan(&retired); err != nil || !retired {
		t.Errorf("manufacturing item retired = %v: %v", retired, err)
	}
	if got := namingChangeCount(t, pool, manufacturing); got != manufacturingChanges+1 {
		t.Errorf("manufacturing count after retirement = %d, want %d", got, manufacturingChanges+1)
	}
}

func namingChangeCount(t *testing.T, pool *pgxpool.Pool, table string) int64 {
	t.Helper()
	var count int64
	err := pool.QueryRow(t.Context(), `SELECT COALESCE((SELECT change_count FROM replica.change_count WHERE account_id=$1 AND table_name=$2),0)`, firstReplicaAccount, table).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	return count
}

type namingColumnKey struct{ table, name string }
type namingColumnAttributes struct {
	position int
	dataType string
	reader   bool
}

func namingColumns(t *testing.T, pool *pgxpool.Pool) map[namingColumnKey]namingColumnAttributes {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT c.relname,a.attname,a.attnum,format_type(a.atttypid,a.atttypmod),
 has_column_privilege('gateway_replica_reader',c.oid,a.attnum,'SELECT')
 FROM pg_attribute a JOIN pg_class c ON c.oid=a.attrelid
 WHERE c.relnamespace='replica'::regnamespace AND c.relkind='r' AND a.attnum>0 AND NOT a.attisdropped`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns := make(map[namingColumnKey]namingColumnAttributes)
	for rows.Next() {
		var key namingColumnKey
		var value namingColumnAttributes
		if err := rows.Scan(&key.table, &key.name, &value.position, &value.dataType, &value.reader); err != nil {
			t.Fatal(err)
		}
		columns[key] = value
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return columns
}

func assertReplicaNamingObjects(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, check := range []struct{ sql, failure string }{
		{`SELECT NOT EXISTS (SELECT FROM information_schema.columns c JOIN pg_get_keywords() k ON k.word=c.column_name
 WHERE c.table_schema='replica' AND (k.catcode='R' OR c.column_name IN ('group','order')))`, "a reserved column name remains"},
		{`SELECT NOT EXISTS (SELECT FROM information_schema.columns WHERE table_schema='replica'
 AND (right(column_name,5)='_date' AND data_type<>'date' OR right(column_name,3)='_at' AND data_type<>'timestamp with time zone'))`, "a date or timestamp has an inconsistent name"},
		{`SELECT to_regclass('replica.product_manufacturing') IS NULL AND to_regclass('replica.product_manufacturing_id_seq') IS NULL
 AND pg_get_serial_sequence('replica.product_manufacturing_items','id')='replica.product_manufacturing_items_id_seq'
 AND NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='replica.product_manufacturing_items'::regclass AND conname !~ '^product_manufacturing_items_')
 AND NOT EXISTS (SELECT FROM pg_indexes WHERE schemaname='replica' AND tablename='product_manufacturing_items' AND indexname !~ '^product_manufacturing_items_')`, "a manufacturing object kept its old name"},
		{`SELECT NOT has_column_privilege('gateway_replica_reader','replica.product_manufacturing_items','raw','SELECT')`, "reader can select the raw manufacturing payload"},
	} {
		var ok bool
		if err := pool.QueryRow(t.Context(), check.sql).Scan(&ok); err != nil || !ok {
			t.Errorf("%s: %v", check.failure, err)
		}
	}
	for _, index := range strings.Fields(`orders_account_id_contact_id_idx orders_account_id_ecommerce_channel_id_idx
 orders_account_id_order_date_olist_id_idx orders_pending_detail_order_date product_categories_account_id_parent_category_id_idx
 quotes_account_id_next_contact_date_olist_id_idx sellers_account_id_tax_id_idx service_orders_account_id_expected_at_olist_id_idx
 service_orders_account_id_completion_date_olist_id_idx`) {
		var valid bool
		if err := pool.QueryRow(t.Context(), `SELECT COALESCE((SELECT indisvalid FROM pg_index WHERE indexrelid=to_regclass('replica.'||$1)),false)`, index).Scan(&valid); err != nil || !valid {
			t.Errorf("missing valid index %s: %v", index, err)
		}
	}
	relations := replicaRelations(t, pool)
	for _, want := range []struct{ table, column, target string }{
		{"orders", "contact_id", "contacts"}, {"orders", "ecommerce_channel_id", "ecommerce_channels"},
		{"product_categories", "parent_category_id", "product_categories"},
		{"product_manufacturing_items", "parent_product_id", "products"},
		{"contact_type_memberships", "contact_type_id", "contact_types"},
	} {
		if !slices.ContainsFunc(relations, func(r replica.Relation) bool {
			return r.SourceTable == want.table && r.SourceColumn == want.column && r.TargetTable == want.target
		}) {
			t.Errorf("missing relation %s.%s to %s", want.table, want.column, want.target)
		}
	}
	if err := replica.CheckRelations(t.Context(), pool, relations); err != nil {
		t.Error(err)
	}
}

// Freight must be checked in this order because it reuses a column name.
var namingRenames = []struct{ table, columns string }{
	{"bank_statement_movements", "value/amount"},
	{"cash_entries", "value/amount"},
	{"contacts", "credit_limit/credit_limit_amount father_cpf/father_tax_id mother_cpf/mother_tax_id"},
	{"crm_actions", "date/occurred_at"},
	{"crm_annotations", "date/occurred_at"},
	{"crm_stages", "order/sort_order"},
	{"intermediaries", "cnpj/tax_id"},
	{"invoice_integrated_payments", "intermediary_cnpj/intermediary_tax_id"},
	{"invoice_items", "additional_info/additional_description note/notes unit_price/unit_price_amount"},
	{"invoices", "amount/total_amount icms_base/icms_base_amount icms_st_base/icms_st_base_amount invoice_amount_with_taxes/total_amount_with_taxes"},
	{"order_integrated_payments", "intermediary_cnpj/intermediary_tax_id"},
	{"order_items", "line_total/total_amount unit_price/unit_price_amount"},
	{"orders", "created_at/order_date customer_id/contact_id ecommerce_id/ecommerce_channel_id total_value/total_amount"},
	{"payables", "balance/balance_amount value/amount"},
	{"picking_order_items", "additional_info/additional_description"},
	{"price_list_exceptions", "price/price_amount promotional_price/promotional_price_amount"},
	{"product_categories", "product_category_id/parent_category_id"},
	{"product_change_logs", "date_time/occurred_at"},
	{"product_costs", "average_cost/average_cost_amount cost_price/cost_price_amount recoverable_taxes/recoverable_tax_amount sales_price/sales_price_amount"},
	{"products", "manufacturing_checked_at/manufacturing_items_checked_at manufacturing_revision/manufacturing_items_revision price/price_amount"},
	{"purchase_order_items", "unit_price/unit_price_amount"},
	{"purchase_orders", "discount/discount_amount freight_amount/sale_freight_amount freight/freight_amount product_total/product_amount total/total_amount"},
	{"quote_items", "quote_additional_description/additional_description unit_price/unit_price_amount"},
	{"quote_template_items", "quote_additional_description/additional_description unit_price/unit_price_amount"},
	{"quote_templates", "next_contact_at/next_contact_date note/notes"},
	{"quotes", "next_contact_at/next_contact_date note/notes"},
	{"receivables", "balance/balance_amount value/amount"},
	{"revenue_expense_categories", "group/group_name"},
	{"sellers", "cpf/tax_id"},
	{"service_orders", "amount/listed_amount completed_at/completion_date discount/discount_amount expected_date/expected_at parts_total/parts_amount service_order_total/total_amount service_total/service_amount"},
	{"services", "price/price_amount"},
	{"shipment_packages", "declared_value/declared_amount issue_date/issued_at"},
	{"stock_movement_logs", "date_time/occurred_at note/notes price/price_amount"},
}

const replicaNamingBefore082 = `
INSERT INTO replica.contacts (account_id,olist_id,credit_limit,father_cpf,mother_cpf,revision)
 SELECT id,1,25,'111','222',1 FROM accounts;
INSERT INTO replica.ecommerce_channels (account_id,olist_id,raw,revision) SELECT id,1,'{}',1 FROM accounts;
INSERT INTO replica.orders (account_id,olist_id,customer_id,ecommerce_id,total_value,created_at,revision)
 SELECT c.account_id,1,c.id,e.id,28,'2026-12-01',1 FROM replica.contacts c JOIN replica.ecommerce_channels e USING (account_id);
INSERT INTO replica.order_items (account_id,order_id,ordinal,quantity,unit_price,raw,revision)
 SELECT account_id,id,0,2,14,'{}',1 FROM replica.orders;
INSERT INTO replica.order_integrated_payments (account_id,order_id,ordinal,intermediary_cnpj,raw,revision)
 SELECT account_id,id,0,'111222','{}',1 FROM replica.orders;
INSERT INTO replica.payables (account_id,olist_id,value,balance,revision) SELECT id,1,20,5,1 FROM accounts;
INSERT INTO replica.receivables (account_id,olist_id,value,balance,revision) SELECT id,1,21,6,1 FROM accounts;
INSERT INTO replica.crm_stages (account_id,olist_id,list_item,revision) SELECT id,1,'{"ordem":3}',1 FROM accounts;
INSERT INTO replica.crm_subjects (account_id,olist_id,revision) SELECT id,1,1 FROM accounts;
INSERT INTO replica.crm_actions (account_id,olist_id,crm_subject_id,date,revision)
 SELECT account_id,1,id,'2026-12-03T09:30:00-03:00',1 FROM replica.crm_subjects;
INSERT INTO replica.crm_annotations (account_id,olist_id,crm_subject_id,date,revision)
 SELECT account_id,1,id,'2026-12-03T10:30:00-03:00',1 FROM replica.crm_subjects;
INSERT INTO replica.revenue_expense_categories (account_id,olist_id,list_item,revision) SELECT id,1,'{"grupo":"Fixed"}',1 FROM accounts;
INSERT INTO replica.bank_statements (account_id,olist_id,revision) SELECT id,1,1 FROM accounts;
INSERT INTO replica.bank_statement_movements (account_id,olist_id,bank_statement_id,value,raw,revision)
 SELECT account_id,1,id,12.10,'{}',1 FROM replica.bank_statements;
INSERT INTO replica.cash_entries (account_id,olist_id,value,revision) SELECT id,1,3.10,1 FROM accounts;
INSERT INTO replica.sellers (account_id,olist_id,list_item,revision) SELECT id,1,'{"contato":{"cpfCnpj":"01234567890"}}',1 FROM accounts;
INSERT INTO replica.intermediaries (account_id,olist_id,list_item,revision) SELECT id,1,'{"cnpj":"12340000000112"}',1 FROM accounts;
INSERT INTO replica.invoices (account_id,olist_id,amount,icms_base,icms_st_base,invoice_amount_with_taxes,revision)
 SELECT id,1,22,19,20,24,1 FROM accounts;
INSERT INTO replica.invoice_items (account_id,invoice_id,ordinal,unit_price,additional_info,note,raw,revision)
 SELECT account_id,id,0,11,'Invoice description','Invoice note','{}',1 FROM replica.invoices;
INSERT INTO replica.invoice_integrated_payments (account_id,invoice_id,ordinal,intermediary_cnpj,raw,revision)
 SELECT account_id,id,0,'222333','{}',1 FROM replica.invoices;
INSERT INTO replica.quotes (account_id,olist_id,next_contact_at,note,revision) SELECT id,1,'2026-12-04','Quote note',1 FROM accounts;
INSERT INTO replica.quote_items (account_id,quote_id,ordinal,unit_price,quote_additional_description,raw,revision)
 SELECT account_id,id,0,8,'Quote description','{}',1 FROM replica.quotes;
INSERT INTO replica.quote_templates (account_id,olist_id,next_contact_at,note,revision)
 SELECT id,1,'2026-12-05','Template note',1 FROM accounts;
INSERT INTO replica.quote_template_items (account_id,quote_template_id,ordinal,unit_price,quote_additional_description,raw,revision)
 SELECT account_id,id,0,9,'Template description','{}',1 FROM replica.quote_templates;
INSERT INTO replica.purchase_orders (account_id,olist_id,discount,freight,freight_amount,product_total,total,revision)
 SELECT id,1,1.10,3.25,9.50,20.00,22.15,1 FROM accounts;
INSERT INTO replica.purchase_order_items (account_id,purchase_order_id,ordinal,unit_price,raw,revision)
 SELECT account_id,id,0,10,'{}',1 FROM replica.purchase_orders;
INSERT INTO replica.service_orders (account_id,olist_id,expected_date,completed_at,amount,service_total,service_order_total,parts_total,discount,revision)
 SELECT id,1,'2026-12-06T08:00:00-03:00','2026-12-07',9,10,11,2,1,1 FROM accounts;
INSERT INTO replica.services (account_id,olist_id,list_item,revision) SELECT id,20,'{"preco":13}',1 FROM accounts;
INSERT INTO replica.product_categories (account_id,olist_id,revision) SELECT id,1,1 FROM accounts;
INSERT INTO replica.product_categories (account_id,olist_id,product_category_id,revision)
 SELECT account_id,2,id,1 FROM replica.product_categories;
INSERT INTO replica.products (account_id,olist_id,price,manufacturing_checked_at,manufacturing_revision,revision)
 SELECT id,1,11,'2026-12-07T13:00:00-03:00',1,1 FROM accounts;
INSERT INTO replica.product_costs (account_id,olist_id,product_id,cost_price,average_cost,sales_price,recoverable_taxes,raw,revision)
 SELECT account_id,1,id,6,7,8,1,'{}',1 FROM replica.products;
INSERT INTO replica.product_change_logs (account_id,olist_id,product_id,date_time,raw,revision)
 SELECT account_id,1,id,'2026-12-07T13:00:00-03:00','{}',1 FROM replica.products;
INSERT INTO replica.product_manufacturing (account_id,parent_product_id,ordinal,quantity,raw,revision)
 SELECT account_id,id,0,3,'{}',1 FROM replica.products;
INSERT INTO replica.stock_items (account_id,olist_id,product_id,revision) SELECT account_id,1,id,1 FROM replica.products;
INSERT INTO replica.stock_movement_logs (account_id,olist_id,stock_item_id,price,date_time,note,raw,revision)
 SELECT account_id,1,id,4,'2026-12-08T14:00:00-03:00','Stock note','{}',1 FROM replica.stock_items;
INSERT INTO replica.picking_orders (account_id,olist_id,revision) SELECT id,1,1 FROM accounts;
INSERT INTO replica.picking_order_items (account_id,picking_order_id,ordinal,additional_info,raw,revision)
 SELECT account_id,id,0,'Picking description','{}',1 FROM replica.picking_orders;
INSERT INTO replica.price_lists (account_id,olist_id,revision) SELECT id,1,1 FROM accounts;
INSERT INTO replica.price_list_exceptions (account_id,price_list_id,ordinal,price,promotional_price,raw,revision)
 SELECT account_id,id,0,15,12,'{}',1 FROM replica.price_lists;
INSERT INTO replica.shipments (account_id,olist_id,revision) SELECT id,1,1 FROM accounts;
INSERT INTO replica.shipment_packages (account_id,olist_id,shipment_id,issue_date,declared_value,raw,revision)
 SELECT account_id,1,id,'2026-12-08T14:30:00-03:00',14,'{}',1 FROM replica.shipments;
INSERT INTO replica.contact_types (account_id,olist_id,revision) SELECT id,1,1 FROM accounts;
INSERT INTO replica.contact_type_memberships (account_id,contact_id,contact_type_id)
 SELECT c.account_id,c.id,t.id FROM replica.contacts c JOIN replica.contact_types t USING (account_id);
`
