//go:build integration

package integration

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// TestReplicaSecurityCatalog verifies across every migrated replica.* table that:
// - gateway_replica_reader cannot login, bypass RLS, or access non-replica schemas,
// - gateway_replica_reader holds no write privileges and no SELECT on raw columns,
// - every replica.* table has RLS enabled, an account_isolation policy, and keep_account trigger,
// - every business foreign key enforces the account ID.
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

	// Every base table in replica must have RLS enabled, account_isolation policy, and keep_account trigger.
	rows, err := pool.Query(ctx, `
SELECT c.relname,
       c.relrowsecurity,
       EXISTS (SELECT 1 FROM pg_policies p WHERE p.schemaname = 'replica' AND p.tablename = c.relname AND p.policyname = 'account_isolation'),
       EXISTS (SELECT 1 FROM pg_trigger tg WHERE tg.tgrelid = c.oid AND NOT tg.tgisinternal AND tg.tgname = 'keep_account')
  FROM pg_class c
 WHERE c.relnamespace = 'replica'::regnamespace AND c.relkind = 'r'
 ORDER BY c.relname`)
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
