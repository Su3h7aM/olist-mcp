//go:build integration

package integration

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// TestBudgetScheduleMigration applies every migration before 059, stores the
// two-share form of D0080, and checks that the legacy arrays survive 061.
func TestBudgetScheduleMigration(t *testing.T) {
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
	dir := filepath.Join("..", "..", "internal", "storage", "migrations")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries { // sorted by name, like the runner
		if entry.Name() >= "059_" {
			break
		}
		body, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(body)); err != nil {
			t.Fatalf("%s: %v", entry.Name(), err)
		}
		if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1)", entry.Name()); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (slug,name,budget_read_percent,budget_write_percent) VALUES
 ('equal','Equal',60,60), ('write_lower','Write lower',80,25), ('read_lower','Read lower',20,70),
 ('read_only','Read only',35,NULL), ('write_only','Write only',NULL,45), ('neither','Neither',NULL,NULL), ('old_default','Old default',50,50)`); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO accounts (slug,name) VALUES ('new_account','New account')"); err != nil {
		t.Fatal(err)
	}
	var legacyRows int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM accounts WHERE jsonb_typeof(budget_schedule) = 'array'`).Scan(&legacyRows); err != nil || legacyRows != 6 {
		t.Fatalf("legacy arrays after migration 061 = %d, %v", legacyRows, err)
	}
	list, err := storage.New(pool, nil).AccountSummaries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{
		"equal": 60, "write_lower": 25, "read_lower": 20, "read_only": 35, "write_only": 45, "old_default": 50,
		"neither": 0, "new_account": 0,
	}
	if len(list) != len(want) {
		t.Fatalf("got %d accounts, want %d", len(list), len(want))
	}
	for _, account := range list {
		percent, ok := want[account.Slug]
		if !ok {
			t.Errorf("unexpected account %s", account.Slug)
			continue
		}
		if percent == 0 {
			if !account.Budget.UsesDefault() {
				t.Errorf("%s budget = %+v, want the default", account.Slug, account.Budget)
			}
			continue
		}
		// One range for the whole week: 24 hours on each of the seven days.
		share, fixed := account.Budget.FixedShare()
		if !fixed || share != percent {
			t.Errorf("%s budget = %+v, want fixed %d%%", account.Slug, account.Budget, percent)
		}
	}
	for _, tc := range []struct{ name, json string }{
		{"empty array", `[]`},
		{"scalar", `50`},
		{"empty object", `{}`},
		{"missing ranges", `{"base_share":50}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := pool.Exec(t.Context(), `UPDATE accounts SET budget_schedule=$1::jsonb WHERE slug='new_account'`, tc.json)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
				t.Fatalf("budget_schedule %s: got %v, want SQLSTATE 23514", tc.json, err)
			}
		})
	}

}
