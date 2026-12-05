//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestIndexedRelations(t *testing.T) {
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

	const migration = "022_indexed_relations.sql"
	dir := filepath.Join("..", "..", "internal", "storage", "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	apply := func(name string) {
		sql, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", name, err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			t.Fatal(err)
		}
	}
	for _, entry := range entries {
		if entry.Name() >= migration {
			break
		}
		apply(entry.Name())
	}
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, slug, name) VALUES ($1, 'first', 'First'), ($2, 'second', 'Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, relationFixture); err != nil {
		t.Fatal(err)
	}
	before := indexedRelationSnapshot(t, pool)
	apply(migration)
	if after := indexedRelationSnapshot(t, pool); after != before {
		t.Fatalf("migration changed a heap file or fixture rows\nbefore %s\nafter  %s", before, after)
	}
	filesBefore, rowsBefore := replicaSnapshot(t, pool)
	apply("023_english_replica_identifiers.sql")
	filesAfter, rowsAfter := replicaSnapshot(t, pool)
	if !maps.Equal(filesBefore, filesAfter) || !maps.Equal(rowsBefore, rowsAfter) {
		t.Fatal("replica rename changed a table, index, sequence, or fixture row")
	}
	_, err = pool.Exec(ctx, setOrderCustomer, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23514")

	historical := replicaRelations(t, pool)
	if len(historical) != 22 {
		t.Fatalf("foreign keys after migration 023 = %d, want 22", len(historical))
	}
	if err := replica.CheckRelations(ctx, pool, historical); err == nil || !strings.Contains(err.Error(), "missing enforced composite foreign key") {
		t.Fatalf("check legacy relations = %v, want a missing composite foreign key error", err)
	}
	t.Run("typed fields and plans", func(t *testing.T) { testRelationRead(t, pool) })
	testCompositeRelationUpgrade(t, pool)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	relations := replicaRelations(t, pool)
	checkRegistryRelations(t, relations, replicaSchema(t, pool))
	if err := replica.CheckRelations(ctx, pool, relations); err != nil {
		t.Fatal(err)
	}
	t.Run("catalog failures", func(t *testing.T) { testRelationCheckFailures(t, pool) })
	t.Run("composite reference", func(t *testing.T) { testCompositeRelation(t, pool) })
}

// The target IDs differ locally even though both accounts have Olist contact 1.
const setOrderCustomer = `UPDATE replica.orders SET customer_id = (
 SELECT id FROM replica.contacts WHERE account_id = $2 AND olist_id = 1
) WHERE account_id = $1 AND olist_id = 1`

func testCompositeRelationUpgrade(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `ALTER TABLE replica.orders DISABLE TRIGGER same_account_customer_id`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, setOrderCustomer, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	const migration = "064_composite_account_foreign_keys.sql"
	err := storage.Migrate(ctx, pool)
	fkErr := requireReplicaSQLState(t, err, "23503")
	if fkErr.ConstraintName != "orders_customer_id_fkey" ||
		!strings.Contains(fkErr.Message, "without a target in the same account") || !strings.Contains(err.Error(), migration) {
		t.Fatalf("upgrade error = %v, want the migration and the constraint with an invalid account reference", err)
	}
	var rolledBack bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('replica.contacts_account_id_id_key') IS NULL
 AND to_regprocedure('replica.check_same_account()') IS NOT NULL
 AND NOT EXISTS (SELECT FROM schema_migrations WHERE name = $1)`, migration).Scan(&rolledBack); err != nil || !rolledBack {
		t.Fatalf("migration rolled back = %t, %v", rolledBack, err)
	}
	if _, err := pool.Exec(ctx, setOrderCustomer, firstReplicaAccount, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `ALTER TABLE replica.orders ENABLE TRIGGER same_account_customer_id`); err != nil {
		t.Fatal(err)
	}
}

const setOrderContact = `UPDATE replica.orders SET contact_id = (
 SELECT id FROM replica.contacts WHERE account_id = $2 AND olist_id = 1
) WHERE account_id = $1 AND olist_id = 1`

func testCompositeRelation(t *testing.T, pool *pgxpool.Pool) {
	ctx := t.Context()
	_, err := pool.Exec(ctx, setOrderContact, firstReplicaAccount, secondReplicaAccount)
	if fkErr := requireReplicaSQLState(t, err, "23503"); fkErr.ConstraintName != "orders_contact_id_fkey" {
		t.Fatalf("cross-account update = %v, want the customer foreign key violation", err)
	}
	result, err := pool.Exec(ctx, `UPDATE replica.orders SET contact_id = NULL WHERE account_id = $1 AND olist_id = 1`, firstReplicaAccount)
	if err != nil || result.RowsAffected() != 1 {
		t.Fatalf("cleared the customer of %d orders, want 1: %v", result.RowsAffected(), err)
	}
	var customerID int64
	if err := pool.QueryRow(ctx, setOrderContact+` RETURNING contact_id`, firstReplicaAccount, firstReplicaAccount).Scan(&customerID); err != nil {
		t.Fatalf("set the customer from the same account: %v", err)
	}
}

const relationFixture = `
INSERT INTO replica.contato (account_id, olist_id, nome, codigo, cpf_cnpj, detail_loaded, raw, revision)
SELECT accounts.id, n, 'Contact', 'C', '000', true,
 '{"situacao":"A","tipoPessoa":"F","email":"fixture@example.invalid","telefone":"555-0100"}', 1
FROM accounts CROSS JOIN generate_series(1, 4096) n;
INSERT INTO replica.produto (account_id, olist_id, nome, sku, detail_loaded, list_item, raw, revision)
SELECT accounts.id, n, 'Product', 'SKU', n <> 3,
 '{"precos":{"preco":3.50}}',
 CASE n WHEN 1 THEN '{"situacao":"A","precos":{"preco":123456789.0123456789},"marca":{"nome":"Brand"}}'::jsonb
        WHEN 2 THEN '{"precos":{"preco":"unknown"}}'::jsonb ELSE '{}'::jsonb END, 1
FROM accounts CROSS JOIN generate_series(1, 4096) n;
INSERT INTO replica.pedido (account_id, olist_id, contato_id, raw, revision)
SELECT account_id, olist_id, id, '{}', 1 FROM replica.contato;
INSERT INTO replica.pedido_item (account_id, pedido_id, produto_id, ordinal, raw, revision)
SELECT p.account_id, p.id, pr.id, 0, '{}', 1 FROM replica.pedido p
JOIN replica.produto pr USING (account_id, olist_id);
INSERT INTO replica.conta_receber (account_id, olist_id, contato_id, data_vencimento, valor, saldo, valor_pago, raw, revision)
SELECT account_id, 1, id, '2026-10-15', 50.25, 40.25, 10, '{"situacao":"parcial"}', 1 FROM replica.contato WHERE olist_id = 1;
INSERT INTO replica.conta_pagar (account_id, olist_id, contato_id, data_vencimento, valor, saldo, valor_pago, raw, revision)
SELECT account_id, 1, id, '2026-10-15', 25.50, 0, 25.50, '{"situacao":"pago"}', 1 FROM replica.contato WHERE olist_id = 1;
INSERT INTO replica.pedido_scan (account_id, revision, ready)
SELECT id, 1, true FROM accounts;
`

func indexedRelationSnapshot(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var snapshot string
	err := pool.QueryRow(t.Context(), `SELECT jsonb_build_object(
 'heaps', (SELECT jsonb_object_agg(relname, pg_relation_filenode(oid)) FROM pg_class
           WHERE relnamespace = 'replica'::regnamespace AND relkind = 'r'),
 'contacts', (SELECT md5(string_agg((id, raw)::text, ',' ORDER BY id)) FROM replica.contato),
 'products', (SELECT md5(string_agg((id, raw, list_item)::text, ',' ORDER BY id)) FROM replica.produto),
 'orders', (SELECT md5(string_agg((id, contato_id, raw)::text, ',' ORDER BY id)) FROM replica.pedido),
 'items', (SELECT md5(string_agg((id, pedido_id, produto_id, raw)::text, ',' ORDER BY id)) FROM replica.pedido_item)
)::text`).Scan(&snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

// Replica object IDs and row value order survive name changes. Compare the
// same objects before and after the rename even though their names differ.
func replicaSnapshot(t *testing.T, pool *pgxpool.Pool) (map[uint32]uint32, map[uint32]string) {
	t.Helper()
	ctx := t.Context()
	rows, err := pool.Query(ctx, `SELECT oid, pg_relation_filenode(oid), relname::text, relkind = 'r'
	 FROM pg_class WHERE relnamespace = 'replica'::regnamespace AND relkind IN ('r', 'i', 'S')`)
	if err != nil {
		t.Fatal(err)
	}
	type object struct {
		ID, File uint32
		Name     string
		Table    bool
	}
	objects, err := pgx.CollectRows(rows, pgx.RowToStructByPos[object])
	if err != nil {
		t.Fatal(err)
	}
	files := make(map[uint32]uint32, len(objects))
	data := make(map[uint32]string)
	for _, obj := range objects {
		files[obj.ID] = obj.File
		if obj.Table {
			table := pgx.Identifier{"replica", obj.Name}.Sanitize()
			var digest string
			err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT md5(COALESCE(string_agg(r::text, ',' ORDER BY r::text), '')) FROM %s r`, table)).Scan(&digest)
			if err != nil {
				t.Fatal(err)
			}
			data[obj.ID] = digest
		}
	}
	return files, data
}

// replicaRelations returns the foreign keys between replica tables, which must all
// enforce the account ID. The only exception is a foreign key to a global code
// lookup: TestCodeLookupSeedAndReferences checks it.
func replicaRelations(t *testing.T, pool *pgxpool.Pool) []replica.Relation {
	t.Helper()
	price, total, amount, sortOrder := "price", "total_value", "value", "order"
	var latest bool
	if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM schema_migrations WHERE name = $1)`, replicaNamingMigration).Scan(&latest); err != nil {
		t.Fatal(err)
	}
	if latest {
		price, total, amount, sortOrder = "price_amount", "total_amount", "amount", "sort_order"
	}
	rows, err := pool.Query(t.Context(), `
SELECT child.relname, a.attname, parent.relname
FROM pg_constraint fk
JOIN pg_class child ON child.oid = fk.conrelid
JOIN pg_class parent ON parent.oid = fk.confrelid
JOIN pg_attribute a ON a.attrelid = child.oid AND a.attnum = fk.conkey[LEAST(2, cardinality(fk.conkey))]
WHERE fk.contype = 'f' AND child.relnamespace = 'replica'::regnamespace AND parent.relnamespace = child.relnamespace
 AND NOT parent.relname = ANY($1)
ORDER BY child.relname, a.attname`, codeLookupTables())
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var relations []replica.Relation
	for rows.Next() {
		var relation replica.Relation
		if err := rows.Scan(&relation.SourceTable, &relation.SourceColumn, &relation.TargetTable); err != nil {
			t.Fatal(err)
		}
		relation.TargetFields = map[string]string{"id": "bigint", "account_id": "uuid"}
		switch relation.TargetTable {
		case "contacts":
			maps.Copy(relation.TargetFields, map[string]string{"name": "text", "code": "text", "tax_id": "text", "status": "text", "person_type": "text", "email": "text", "phone": "text"})
		case "products":
			maps.Copy(relation.TargetFields, map[string]string{"description": "text", "sku": "text", "status": "text", price: "numeric"})
		case "orders":
			relation.TargetFields[total] = "numeric"
		case "shipments":
			relation.TargetFields["identification"] = "text"
		case "receivables", "payables":
			maps.Copy(relation.TargetFields, map[string]string{"status": "text", amount: "numeric"})
		case "crm_stages":
			maps.Copy(relation.TargetFields, map[string]string{"description": "text", sortOrder: "bigint"})
		case "picking_orders":
			relation.TargetFields["status"] = "bigint"
		case "stock_items":
			relation.TargetFields["balance"] = "numeric"
		case "service_orders":
			relation.TargetFields["service_order_number"] = "text"
		case "crm_subjects":
			relation.TargetFields["subject"] = "text"
		case "bank_accounts", "deposits", "financial_accounts", "price_lists", "product_categories", "revenue_expense_categories":
			relation.TargetFields["description"] = "text"
		case "bank_statements", "cash_entries", "invoices", "purchase_orders", "quotes", "quote_templates":
		default:
			relation.TargetFields["name"] = "text"
		}
		relations = append(relations, relation)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return relations
}

// replicaSchema returns the tables and the table.column pairs of the database.
func replicaSchema(t *testing.T, pool *pgxpool.Pool) map[string]bool {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT table_name FROM information_schema.tables WHERE table_schema = 'replica'`)
	if err != nil {
		t.Fatal(err)
	}
	schema, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	present := make(map[string]bool, len(schema))
	for _, table := range schema {
		present[table] = true
	}
	rows, err = pool.Query(t.Context(), `SELECT table_name || '.' || column_name FROM information_schema.columns WHERE table_schema = 'replica'`)
	if err != nil {
		t.Fatal(err)
	}
	columns, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range columns {
		present[column] = true
	}
	return present
}

// checkRegistryRelations compares the registry with the foreign keys of the
// snapshot. A relation that a later migration adds is absent from it: its column
// or its table does not exist yet, or an older migration still names the table
// with its previous name.
func checkRegistryRelations(t *testing.T, relations []replica.Relation, schema map[string]bool) {
	t.Helper()
	type edge struct{ source, column, target string }
	registered := make(map[string]bool)
	for _, spec := range replica.Registry() {
		registered[spec.TableName()] = true
	}
	actual := make(map[edge]bool, len(relations))
	for _, relation := range relations {
		if registered[relation.SourceTable] && registered[relation.TargetTable] {
			actual[edge{relation.SourceTable, relation.SourceColumn, relation.TargetTable}] = true
		}
	}
	for _, spec := range replica.Registry() {
		for _, relation := range spec.Relations {
			if !schema[spec.TableName()] || !schema[relation.Target.TableName()] || !schema[spec.TableName()+"."+relation.Column] {
				continue
			}
			key := edge{spec.TableName(), relation.Column, relation.Target.TableName()}
			if !actual[key] {
				t.Errorf("registry relation has no matching foreign key: %+v", key)
			}
			delete(actual, key)
		}
	}
	for key := range actual {
		t.Errorf("foreign key is missing from the registry: %+v", key)
	}
}

func testRelationCheckFailures(t *testing.T, pool *pgxpool.Pool) {
	ctx := t.Context()
	relation := replica.Relation{
		SourceTable: "orders", SourceColumn: "contact_id", TargetTable: "contacts",
		TargetFields: map[string]string{"phone": "text"},
	}
	for _, test := range []struct{ name, sql, want string }{
		{"missing foreign key", `ALTER TABLE replica.orders DROP CONSTRAINT orders_contact_id_fkey`, "missing enforced composite foreign key"},
		{"single column foreign key", `ALTER TABLE replica.orders DROP CONSTRAINT orders_contact_id_fkey,
		 ADD CONSTRAINT orders_contact_id_fkey FOREIGN KEY (contact_id) REFERENCES replica.contacts (id)`, "missing enforced composite foreign key"},
		{"full match", `ALTER TABLE replica.orders DROP CONSTRAINT orders_contact_id_fkey,
		 ADD CONSTRAINT orders_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id) MATCH FULL`, "missing enforced composite foreign key"},
		{"unvalidated foreign key", `ALTER TABLE replica.orders DROP CONSTRAINT orders_contact_id_fkey,
		 ADD CONSTRAINT orders_contact_id_fkey FOREIGN KEY (account_id, contact_id) REFERENCES replica.contacts (account_id, id) NOT VALID`, "missing enforced composite foreign key"},
		{"disabled native triggers", `ALTER TABLE replica.orders DISABLE TRIGGER ALL`, "missing enforced composite foreign key"},
		{"index key order", `DROP INDEX replica.orders_account_id_contact_id_idx;
		 CREATE INDEX ON replica.orders (contact_id, account_id)`, "missing index"},
		{"partial index", `DROP INDEX replica.orders_account_id_contact_id_idx;
		 CREATE INDEX ON replica.orders (account_id, contact_id) WHERE deleted_at IS NULL`, "missing index"},
		{"target type", `ALTER TABLE replica.contacts RENAME COLUMN phone TO fixture_phone;
		 ALTER TABLE replica.contacts ADD COLUMN phone bigint`, "missing or incorrect typed target columns [phone]"},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, test.sql); err != nil {
				t.Fatal(err)
			}
			if err := replica.CheckRelations(ctx, tx, []replica.Relation{relation}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("check = %v, want %q", err, test.want)
			}
		})
	}
}

func testRelationRead(t *testing.T, pool *pgxpool.Pool) {
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `ANALYZE replica.contacts, replica.products, replica.orders, replica.order_items`); err != nil {
		t.Fatal(err)
	}
	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var fields string
	err = tx.QueryRow(ctx, `SELECT jsonb_build_object(
 'contact', (SELECT jsonb_build_array(name, code, tax_id, status, person_type, email, phone) FROM replica.contacts WHERE olist_id = 1),
 'products', (SELECT jsonb_agg(jsonb_build_array(name, sku, status, price, brand) ORDER BY olist_id) FROM replica.products WHERE olist_id <= 3)
)::text`).Scan(&fields)
	const want = `{"contact": ["Contact", "C", "000", "A", "F", "fixture@example.invalid", "555-0100"], "products": [["Product", "SKU", "A", 123456789.0123456789, "Brand"], ["Product", "SKU", null, null, null], ["Product", "SKU", null, 3.50, null]]}`
	if err != nil || fields != want {
		t.Fatalf("typed fields = %s, want %s: %v", fields, want, err)
	}

	for _, test := range []struct{ query, table, key string }{
		{`SELECT p.id FROM replica.contacts c JOIN replica.orders p
		  ON p.account_id = c.account_id AND p.customer_id = c.id WHERE c.account_id = $1 AND c.olist_id = 1`, "orders", "customer_id"},
		{`SELECT i.id FROM replica.products pr JOIN replica.order_items i
		  ON i.account_id = pr.account_id AND i.product_id = pr.id WHERE pr.account_id = $1 AND pr.olist_id = 1`, "order_items", "product_id"},
	} {
		var raw []byte
		if err := tx.QueryRow(ctx, `EXPLAIN (ANALYZE, FORMAT JSON) `+test.query, firstReplicaAccount).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var explain []struct{ Plan relationPlan }
		if err := json.Unmarshal(raw, &explain); err != nil || len(explain) != 1 {
			t.Fatalf("decode plan %s: %v", raw, err)
		}
		plan := explain[0].Plan
		if plan.ActualRows != 1 || !plan.usesRelationIndex(test.table, test.key) {
			t.Fatalf("expected one row and an index scan on %s (%s): %s", test.table, test.key, raw)
		}
		t.Logf("%s: index scan on (account_id, %s), one row", test.table, test.key)
	}
}

type relationPlan struct {
	NodeType   string  `json:"Node Type"`
	Table      string  `json:"Relation Name"`
	IndexCond  string  `json:"Index Cond"`
	ActualRows float64 `json:"Actual Rows"`
	Plans      []relationPlan
}

func (p relationPlan) usesRelationIndex(table, key string) bool {
	if p.Table == table && (p.NodeType == "Index Scan" || p.NodeType == "Index Only Scan") {
		return strings.Contains(p.IndexCond, "account_id =") && strings.Contains(p.IndexCond, key+" =")
	}
	for _, child := range p.Plans {
		if child.usesRelationIndex(table, key) {
			return true
		}
	}
	return false
}
