//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestBudgetShareMigrationKeepsExistingOverrides(t *testing.T) {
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
	for _, name := range []string{"001_initial.sql", "017_account_budget_share.sql"} {
		body, err := os.ReadFile(filepath.Join("..", "..", "internal", "storage", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(body)); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1)", name); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (slug,name,budget_read_percent,budget_write_percent)
 VALUES ('explicit','Explicit',80,25), ('old_default','Old default',DEFAULT,DEFAULT)`); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO accounts (slug,name) VALUES ('new_account','New account')"); err != nil {
		t.Fatal(err)
	}
	store := storage.New(pool, nil)
	list, err := store.AccountSummaries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]accounts.BudgetShare{
		"explicit": {ReadPercent: 80, WritePercent: 25}, "old_default": {ReadPercent: 50, WritePercent: 50}, "new_account": {},
	}
	if len(list) != len(want) {
		t.Fatalf("got %d accounts, want %d", len(list), len(want))
	}
	for _, account := range list {
		if share, ok := want[account.Slug]; !ok || account.BudgetShare != share {
			t.Errorf("%s budget = %+v, want %+v", account.Slug, account.BudgetShare, share)
		}
	}
	var bothNull bool
	if err := pool.QueryRow(ctx, "SELECT budget_read_percent IS NULL AND budget_write_percent IS NULL FROM accounts WHERE slug='new_account'").Scan(&bothNull); err != nil || !bothNull {
		t.Fatalf("new account starts with both columns NULL = %t: %v", bothNull, err)
	}
}
