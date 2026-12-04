//go:build integration

package integration

import (
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// TestReplicaSecurityCatalog verifies across every migrated replica.* table that:
// - gateway_replica_reader cannot login, bypass RLS, or access non-replica schemas,
// - gateway_replica_reader holds no write privileges and no SELECT on raw columns,
// - every replica.* table has RLS enabled, an account_isolation policy, and keep_account trigger,
// - every replica-to-replica FK has a same_account_<column> trigger.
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

	// Zero table privileges outside the replica schema, except the explicitly
	// RLS-protected public.replica_window_members (migration 055).
	var nonReplicaPrivs int
	if err := pool.QueryRow(ctx, `
SELECT count(*)
  FROM information_schema.table_privileges
 WHERE grantee = 'gateway_replica_reader'
   AND NOT (table_schema = 'replica' OR (table_schema = 'public' AND table_name = 'replica_window_members'))`).Scan(&nonReplicaPrivs); err != nil {
		t.Fatal(err)
	}
	if nonReplicaPrivs != 0 {
		t.Errorf("gateway_replica_reader holds %d unexpected table privileges outside replica schema", nonReplicaPrivs)
	}
	var windowProtected bool
	if err := pool.QueryRow(ctx, `
SELECT c.relrowsecurity
   AND EXISTS (SELECT 1 FROM pg_policies p WHERE p.schemaname = 'public' AND p.tablename = 'replica_window_members' AND p.policyname = 'account_isolation')
  FROM pg_class c
 WHERE c.relnamespace = 'public'::regnamespace AND c.relname = 'replica_window_members'`).Scan(&windowProtected); err != nil {
		t.Fatal(err)
	}
	if !windowProtected {
		t.Error("public.replica_window_members must have RLS enabled and account_isolation policy")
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

	// Every single-column FK between replica tables must have a same_account_<column> trigger.
	fkRows, err := pool.Query(ctx, `
SELECT child.relname,
       src.attname,
       EXISTS (
         SELECT 1 FROM pg_trigger tg
          WHERE tg.tgrelid = child.oid
            AND NOT tg.tgisinternal
            AND tg.tgname = 'same_account_' || src.attname
       )
  FROM pg_constraint fk
  JOIN pg_class child ON child.oid = fk.conrelid AND child.relnamespace = 'replica'::regnamespace
  JOIN pg_class parent ON parent.oid = fk.confrelid AND parent.relnamespace = 'replica'::regnamespace
  JOIN pg_attribute src ON src.attrelid = child.oid AND src.attnum = fk.conkey[1]
 WHERE fk.contype = 'f' AND array_length(fk.conkey, 1) = 1
 ORDER BY child.relname, src.attname`)
	if err != nil {
		t.Fatal(err)
	}
	defer fkRows.Close()
	for fkRows.Next() {
		var table, col string
		var protected bool
		if err := fkRows.Scan(&table, &col, &protected); err != nil {
			t.Fatal(err)
		}
		if !protected {
			t.Errorf("replica.%s(%s) foreign key is missing same_account_%s trigger", table, col, col)
		}
	}
	if err := fkRows.Err(); err != nil {
		t.Fatal(err)
	}
}
