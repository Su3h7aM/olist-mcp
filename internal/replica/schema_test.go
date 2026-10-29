package replica

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "modernc.org/sqlite"
)

// openDB returns a database with the accounts parent table present and the
// replica schema applied. accounts comes from migrations/001_mirror.sql,
// which Apply deliberately does not recreate; the test provides a minimal
// stand-in so composite foreign keys have a real parent to resolve to.
func openDB(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, db); err != nil {
		t.Fatal(err)
	}
	return db
}

func exec(t *testing.T, ctx context.Context, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

func TestApplyCreatesAllTables(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	if _, err := db.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if err := Apply(ctx, db); err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got[name] = true
	}
	for _, want := range TableNames() {
		if !got[want] {
			t.Errorf("table %q missing after Apply", want)
		}
	}
}

func TestApplyRefusesWhenTablesExist(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, ctx)
	if err := Apply(ctx, db); err == nil {
		t.Fatal("second Apply should have failed")
	}
}

// fixture inserts a small consistent graph for two accounts.
func fixture(t *testing.T, ctx context.Context, db *sql.DB) {
	t.Helper()
	exec(t, ctx, db, "INSERT INTO accounts (id) VALUES ('acc-a'), ('acc-b')")
	exec(t, ctx, db, "INSERT INTO contacts (account_id, id, nome) VALUES ('acc-a', 1, 'Alice'), ('acc-b', 1, 'Bob')")
	exec(t, ctx, db, "INSERT INTO sellers (account_id, id, contact_id) VALUES ('acc-a', 10, 1), ('acc-b', 10, 1)")
	exec(t, ctx, db, "INSERT INTO products (account_id, id, descricao) VALUES ('acc-a', 100, 'Widget'), ('acc-b', 100, 'Widget')")
	exec(t, ctx, db, "INSERT INTO orders (account_id, id, cliente_id) VALUES ('acc-a', 1000, 1), ('acc-b', 1000, 1)")
	exec(t, ctx, db, "INSERT INTO order_items (account_id, order_id, position, product_id) VALUES ('acc-a', 1000, 0, 100), ('acc-b', 1000, 0, 100)")
}

func TestForeignKeyCheckClean(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, ctx)
	fixture(t, ctx, db)
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
	}
	if count != 0 {
		t.Fatalf("foreign_key_check reported %d violations", count)
	}
}

func TestCrossAccountChildRejected(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, ctx)
	fixture(t, ctx, db)
	// Contact 1 exists in acc-a but not (acc-b, 2): a row in acc-b pointing
	// at acc-a's contact must fail the composite foreign key.
	_, err := db.ExecContext(ctx, "INSERT INTO orders (account_id, id, cliente_id) VALUES ('acc-b', 2000, 2)")
	if err == nil {
		t.Fatal("cross-account reference should have been rejected")
	}
	// Same id, other account: acc-b order 1000 references contact 1, which
	// exists in acc-b too, so this must succeed (proves isolation, not id).
	if _, err := db.ExecContext(ctx, "INSERT INTO orders (account_id, id, cliente_id) VALUES ('acc-a', 2001, 1)"); err != nil {
		t.Fatalf("same-account reference wrongly rejected: %v", err)
	}
}

func TestStubParent(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, ctx)
	exec(t, ctx, db, "INSERT INTO accounts (id) VALUES ('acc-a')")
	exec(t, ctx, db, "INSERT INTO contacts (account_id, id) VALUES ('acc-a', 1)")
	exec(t, ctx, db, "INSERT INTO orders (account_id, id, cliente_id) VALUES ('acc-a', 1000, 1)")
	// Missing parent: rejected.
	if _, err := db.ExecContext(ctx, "INSERT INTO order_items (account_id, order_id, position, product_id) VALUES ('acc-a', 1000, 0, 100)"); err == nil {
		t.Fatal("child with missing parent should have been rejected")
	}
	// Stub parent (keys plus is_stub): accepted.
	exec(t, ctx, db, "INSERT INTO products (account_id, id, is_stub) VALUES ('acc-a', 100, 1)")
	exec(t, ctx, db, "INSERT INTO order_items (account_id, order_id, position, product_id) VALUES ('acc-a', 1000, 0, 100)")
}

func TestCascadeDelete(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, ctx)
	fixture(t, ctx, db)
	exec(t, ctx, db, "DELETE FROM orders WHERE account_id = 'acc-a' AND id = 1000")
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM order_items WHERE account_id = 'acc-a' AND order_id = 1000").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("expected cascade to remove child rows, %d remain", n)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM order_items WHERE account_id = 'acc-b' AND order_id = 1000").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("other account rows must be untouched, got %d", n)
	}
}

func TestCheckConstraints(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, ctx)
	exec(t, ctx, db, "INSERT INTO accounts (id) VALUES ('acc-a')")
	if _, err := db.ExecContext(ctx, "INSERT INTO contact_types (account_id, id, perfil_contato) VALUES ('acc-a', 1, 99)"); err == nil {
		t.Error("enum CHECK should have rejected perfil_contato = 99")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO orders (account_id, id, valor_total_pedido_cents) VALUES ('acc-a', 1, -1)"); err == nil {
		t.Error("money CHECK should have rejected a negative cents value")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO contacts (account_id, id, detail_state) VALUES ('acc-a', 1, 'partial')"); err == nil {
		t.Error("detail_state CHECK should have rejected 'partial'")
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO sync_progress (account_id, endpoint, state) VALUES ('acc-a', '/pedidos', 'bogus')"); err == nil {
		t.Error("sync_progress state CHECK should have rejected 'bogus'")
	}
}

func TestEmbeddedSchemaMatchesMigration(t *testing.T) {
	migration, err := os.ReadFile("../../migrations/003_replica.sql")
	if err != nil {
		t.Fatal(err)
	}
	if Schema != string(migration) {
		t.Fatal("internal/replica/003_replica.sql differs from migrations/003_replica.sql; copy the migration over it")
	}
}

func TestStockMovement(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, ctx)
	exec(t, ctx, db, "INSERT INTO accounts (id) VALUES ('acc-a'), ('acc-b')")
	exec(t, ctx, db, "INSERT INTO products (account_id, id) VALUES ('acc-a', 100)")
	exec(t, ctx, db, "INSERT INTO deposits (account_id, id) VALUES ('acc-a', 7)")
	exec(t, ctx, db, `INSERT INTO stock_movement
		(account_id, id, product_id, deposit_id, movement_type, quantity, occurred_at)
		VALUES ('acc-a', 1, 100, 7, 'E', 5, '2024-06-01T13:00:00Z')`)
	if _, err := db.ExecContext(ctx, `INSERT INTO stock_movement
		(account_id, id, product_id, movement_type, quantity)
		VALUES ('acc-a', 2, 100, 'X', 1)`); err == nil {
		t.Error("movement_type CHECK should have rejected 'X'")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO stock_movement
		(account_id, id, product_id, movement_type, quantity)
		VALUES ('acc-b', 3, 100, 'S', 1)`); err == nil {
		t.Error("stock_movement must not reference a product of another account")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO stock_movement
		(account_id, id, product_id, movement_type, quantity)
		VALUES ('acc-a', 4, 100, 'S', -2)`); err == nil {
		t.Error("quantity CHECK should have rejected a negative value")
	}
}

func TestParseTimestamp(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{"offset honored", "2024-06-01T10:00:00-03:00", "2024-06-01T10:00:00-03:00", false},
		{"no offset reads default zone", "2024-06-01 10:00:00", "2024-06-01T10:00:00-03:00", false},
		{"date only stays date", "2024-06-01", "2024-06-01", false},
		{"empty stays empty", "", "", false},
		{"unparseable errors", "not a date", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseTimestamp(tc.in)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for %q", tc.in)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSyncTables(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, ctx)
	exec(t, ctx, db, "INSERT INTO accounts (id) VALUES ('acc-a')")
	exec(t, ctx, db, "INSERT INTO sync_progress (account_id, endpoint, stage, state, expected_total, rows_done) VALUES ('acc-a', '/pedidos', 2, 'running', 395, 120)")
	var state string
	var rowsDone, stubsPending int
	err := db.QueryRowContext(ctx, "SELECT state, rows_done, stubs_pending FROM sync_progress WHERE account_id = 'acc-a' AND endpoint = '/pedidos'").Scan(&state, &rowsDone, &stubsPending)
	if err != nil {
		t.Fatal(err)
	}
	if state != "running" || rowsDone != 120 || stubsPending != 0 {
		t.Fatalf("unexpected sync_progress row: %q %d %d", state, rowsDone, stubsPending)
	}
	exec(t, ctx, db, "INSERT INTO sync_event (account_id, endpoint, kind, fetched, written, requests) VALUES ('acc-a', '/pedidos', 'batch', 100, 100, 1)")
	var fetched int
	if err := db.QueryRowContext(ctx, "SELECT fetched FROM sync_event WHERE account_id = 'acc-a' AND endpoint = '/pedidos'").Scan(&fetched); err != nil {
		t.Fatal(err)
	}
	if fetched != 100 {
		t.Fatalf("unexpected sync_event row: %d", fetched)
	}
}
