//go:build integration

package integration

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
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

	checkDeclaredRelations(t, pool)
	var legacyFunctionsRemoved bool
	if err := pool.QueryRow(ctx, `SELECT to_regprocedure('replica.check_same_account()') IS NULL
 AND to_regprocedure('replica.protect_reference(regclass, name)') IS NULL`).Scan(&legacyFunctionsRemoved); err != nil {
		t.Fatal(err)
	}
	if !legacyFunctionsRemoved {
		t.Error("replica still has legacy reference trigger functions")
	}
}

// checkDeclaredRelations compares the foreign keys of PostgreSQL with the
// relations that the registry declares. Each key must be an enforced, validated
// (account_id, column) -> (account_id, id) key with a btree index on its source.
func checkDeclaredRelations(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	declared := make(map[string]bool)
	for _, spec := range replica.Registry() {
		for _, relation := range spec.Relations {
			declared[spec.TableName()+"."+relation.Column+" -> "+relation.Target.TableName()] = true
		}
	}
	rows, err := pool.Query(t.Context(), `
SELECT child.relname, a.attname, parent.relname,
 cardinality(fk.conkey) = 2 AND fk.convalidated AND fk.conenforced AND NOT fk.condeferrable AND fk.confmatchtype = 's'
  AND fk.conkey[1] = (SELECT attnum FROM pg_attribute WHERE attrelid = child.oid AND attname = 'account_id')
  AND fk.confkey[1] = (SELECT attnum FROM pg_attribute WHERE attrelid = parent.oid AND attname = 'account_id')
  AND fk.confkey[2] = (SELECT attnum FROM pg_attribute WHERE attrelid = parent.oid AND attname = 'id'),
 EXISTS (SELECT FROM pg_index idx JOIN pg_class ic ON ic.oid = idx.indexrelid JOIN pg_am am ON am.oid = ic.relam
  WHERE idx.indrelid = child.oid AND am.amname = 'btree' AND idx.indisvalid AND idx.indisready AND idx.indislive
   AND idx.indpred IS NULL AND idx.indnkeyatts >= 2 AND idx.indkey[0] = fk.conkey[1] AND idx.indkey[1] = a.attnum)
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
	found := make(map[string]bool)
	for rows.Next() {
		var child, column, parent string
		var enforced, indexed bool
		if err := rows.Scan(&child, &column, &parent, &enforced, &indexed); err != nil {
			t.Fatal(err)
		}
		name := child + "." + column + " -> " + parent
		found[name] = true
		if !declared[name] {
			t.Errorf("foreign key %s is not declared in the registry", name)
		}
		if !enforced {
			t.Errorf("foreign key %s is not an enforced composite key on (account_id, id)", name)
		}
		if !indexed {
			t.Errorf("foreign key %s has no btree index on (account_id, %s)", name, column)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(found) == 0 {
		t.Fatal("no business foreign keys found in replica schema")
	}
	for name := range declared {
		if !found[name] {
			t.Errorf("declared relation %s has no foreign key", name)
		}
	}
}

// TestReplicaCodeLookupsHoldContractCodes checks that every code of the contract
// enums that a lookup serves is a row of that lookup, so no projection breaks
// its foreign key.
func TestReplicaCodeLookupsHoldContractCodes(t *testing.T) {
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
	for table, scopes := range replica.CodeLookupScopes() {
		rows, err := pool.Query(ctx, `SELECT code::text FROM replica.`+pgx.Identifier{table}.Sanitize())
		if err != nil {
			t.Fatal(err)
		}
		held := make(map[string]bool)
		for rows.Next() {
			var code string
			if err := rows.Scan(&code); err != nil {
				t.Fatal(err)
			}
			held[code] = true
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		for _, scope := range scopes {
			values := catalog.EnumValues(scope)
			if len(values) == 0 {
				t.Errorf("%s: scope %s has no contract enum", table, scope)
			}
			for _, code := range values {
				if !held[code] {
					t.Errorf("replica.%s lacks code %q of %s", table, code, scope)
				}
			}
		}
	}
}

func codeLookupTables() []string {
	var tables []string
	for _, lookup := range replica.CodeLookups() {
		tables = append(tables, lookup.Table)
	}
	return tables
}
