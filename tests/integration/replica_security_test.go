//go:build integration

package integration

import (
	"maps"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// TestReplicaSecurityCatalog verifies across every migrated replica.* table that:
// - gateway_replica_reader cannot login, bypass RLS, or access non-replica schemas,
// - gateway_replica_reader holds no write privileges and no SELECT on raw columns,
// - every replica.* table has RLS enabled,
// - every account table has an account_isolation policy and keep_account trigger,
// - every global code lookup holds no account data and only readers' global_read policy,
// - every foreign key between replica tables enforces the account ID, unless its target is a code lookup.
func TestReplicaSecurityCatalog(t *testing.T) {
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

	var unsafeRole int
	if err := pool.QueryRow(ctx, `
SELECT count(*)
  FROM pg_roles
 WHERE rolname = 'gateway_replica_reader'
   AND (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb OR rolreplication OR rolcanlogin)`).Scan(&unsafeRole); err != nil {
		t.Fatal(err)
	}
	if unsafeRole != 0 {
		t.Fatal("gateway_replica_reader has unsafe role attributes")
	}

	// Zero table privileges outside the replica schema.
	var nonReplicaPrivs int
	if err := pool.QueryRow(ctx, `
SELECT count(*)
  FROM information_schema.table_privileges
 WHERE grantee = 'gateway_replica_reader'
   AND table_schema <> 'replica'`).Scan(&nonReplicaPrivs); err != nil {
		t.Fatal(err)
	}
	if nonReplicaPrivs != 0 {
		t.Errorf("gateway_replica_reader holds %d unexpected table privileges outside replica schema", nonReplicaPrivs)
	}
	// Zero write privileges anywhere and zero SELECT on any replica.*.raw column.
	var writePrivs int
	if err := pool.QueryRow(ctx, `
SELECT count(*)
  FROM information_schema.table_privileges
 WHERE grantee = 'gateway_replica_reader' AND privilege_type <> 'SELECT'`).Scan(&writePrivs); err != nil {
		t.Fatal(err)
	}
	if writePrivs != 0 {
		t.Errorf("gateway_replica_reader holds %d non-SELECT table privileges", writePrivs)
	}

	var rawPrivs int
	if err := pool.QueryRow(ctx, `
SELECT count(*)
  FROM information_schema.column_privileges
 WHERE grantee = 'gateway_replica_reader' AND table_schema = 'replica' AND column_name = 'raw'`).Scan(&rawPrivs); err != nil {
		t.Fatal(err)
	}
	if rawPrivs != 0 {
		t.Errorf("gateway_replica_reader holds %d privileges on replica.*.raw columns", rawPrivs)
	}

	// The global code lookups are the only tables without account data. The list
	// comes from the registry, so no other table can skip the account checks.
	lookups := codeLookupTables()
	var safeLookups int
	if err := pool.QueryRow(ctx, `
SELECT count(*)
  FROM pg_class c
 WHERE c.relnamespace = 'replica'::regnamespace AND c.relname = ANY($1) AND c.relrowsecurity
   AND NOT EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'account_id' AND NOT a.attisdropped)
   AND ARRAY(SELECT p.policyname || ':' || p.cmd || ':' || array_to_string(p.roles, ',') FROM pg_policies p
              WHERE p.schemaname = 'replica' AND p.tablename = c.relname) = ARRAY['global_read:SELECT:gateway_replica_reader']`, lookups).Scan(&safeLookups); err != nil {
		t.Fatal(err)
	}
	if safeLookups != len(lookups) {
		t.Errorf("safe code lookups = %d, want %d", safeLookups, len(lookups))
	}

	// Every base table in replica must have RLS enabled. Account tables also need
	// the account_isolation policy and keep_account trigger.
	rows, err := pool.Query(ctx, `
SELECT c.relname,
       c.relrowsecurity,
       EXISTS (SELECT 1 FROM pg_policies p WHERE p.schemaname = 'replica' AND p.tablename = c.relname AND p.policyname = 'account_isolation'),
       EXISTS (SELECT 1 FROM pg_trigger tg WHERE tg.tgrelid = c.oid AND NOT tg.tgisinternal AND tg.tgname = 'keep_account')
  FROM pg_class c
 WHERE c.relnamespace = 'replica'::regnamespace AND c.relkind = 'r' AND NOT c.relname = ANY($1)
 ORDER BY c.relname`, lookups)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	tableCount := 0
	for rows.Next() {
		var name string
		var rls, policy, keepAccount bool
		if err := rows.Scan(&name, &rls, &policy, &keepAccount); err != nil {
			t.Fatal(err)
		}
		tableCount++
		if !rls {
			t.Errorf("replica.%s does not have ROW LEVEL SECURITY enabled", name)
		}
		if !policy {
			t.Errorf("replica.%s is missing account_isolation RLS policy", name)
		}
		if !keepAccount && name != "change_count" {
			t.Errorf("replica.%s is missing keep_account trigger", name)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if tableCount == 0 {
		t.Fatal("no tables found in replica schema")
	}

	relations := replicaRelations(t, pool)
	if len(relations) == 0 {
		t.Fatal("no business foreign keys found in replica schema")
	}
	if err := replica.CheckRelations(ctx, pool, relations); err != nil {
		t.Fatal(err)
	}
	var legacyFunctionsRemoved bool
	if err := pool.QueryRow(ctx, `SELECT to_regprocedure('replica.check_same_account()') IS NULL
 AND to_regprocedure('replica.protect_reference(regclass, name)') IS NULL`).Scan(&legacyFunctionsRemoved); err != nil {
		t.Fatal(err)
	}
	if !legacyFunctionsRemoved {
		t.Error("replica still has legacy reference trigger functions")
	}
}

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

func codeLookupTables() []string {
	var tables []string
	for _, lookup := range replica.CodeLookups() {
		tables = append(tables, lookup.Table)
	}
	return tables
}

const replicaNamingMigration = "082_standardize_replica_naming.sql"
