//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestCredentialGrantsMigration(t *testing.T) {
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
	if _, err := pool.Exec(ctx, "CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"001_initial.sql", "002_account_identity.sql", "003_credentials_access_log.sql", "004_dashboard.sql"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "internal", "storage", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(data)); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1)", name); err != nil {
			t.Fatal(err)
		}
	}

	store := storage.New(pool, nil)
	if _, err := pool.Exec(ctx, "INSERT INTO accounts (slug, name) VALUES ('a', 'Account A'), ('b', 'Account B')"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"assigned", "unassigned"} {
		hash := policy.HashToken("test-" + name)
		// Seed the pre-migration schema with the columns it supported.
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO credentials (name, token_prefix, token_hash)
			VALUES ($1, 'test', $2) RETURNING id::text`, name, hash[:]).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO admin_audit (action, target) VALUES ('credential.create', $1)", id); err != nil {
			t.Fatal(err)
		}
		if name == "assigned" {
			if _, err := pool.Exec(ctx, "INSERT INTO credential_accounts (credential_id, account_id) SELECT $1, id FROM accounts", id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := pool.Exec(ctx, `INSERT INTO credential_operations (credential_id, operation_id, method, fixed_filters)
		 VALUES ($1, 'ListarContasReceberAction', 'GET', '{"situacao":["atrasadas"]}')`, id); err != nil {
			t.Fatal(err)
		}
	}

	for range 2 {
		if err := storage.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	var oldAuditRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE action = 'credential.create' AND fixed_filters_changed IS NULL`).Scan(&oldAuditRows); err != nil {
		t.Fatal(err)
	}
	if oldAuditRows != 2 {
		t.Fatalf("old audit rows = %d, want 2", oldAuditRows)
	}
	for name, slugs := range map[string][]string{"assigned": {"a", "b"}, "unassigned": {""}} {
		stored, err := store.CredentialByTokenHash(ctx, policy.HashToken("test-"+name))
		if err != nil {
			t.Fatal(err)
		}
		var want []storage.OperationGrant
		for _, slug := range slugs {
			want = append(want, storage.OperationGrant{
				AccountSlug: slug, OperationID: "ListarContasReceberAction", Method: "GET",
				FixedFilters: map[string][]string{"situacao": {"atrasadas"}},
			})
		}
		if !reflect.DeepEqual(stored.Operations, want) {
			t.Fatalf("%s grants = %+v, want %+v", name, stored.Operations, want)
		}
	}
}
