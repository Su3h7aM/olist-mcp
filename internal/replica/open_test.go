package replica

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func openAt(t *testing.T, ctx context.Context, path string) Pair {
	t.Helper()
	pair, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pair.Close() })
	return pair
}

func TestOpenFreshPathCreatesSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "replica.db")
	pair := openAt(t, ctx, path)
	rows, err := pair.Writer.QueryContext(ctx, "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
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
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !got["accounts"] {
		t.Error("accounts stand-in missing after Open")
	}
	for _, want := range TableNames() {
		if !got[want] {
			t.Errorf("table %q missing after Open", want)
		}
	}
}

func TestOpenReopenKeepsData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "replica.db")
	pair := openAt(t, ctx, path)
	if _, err := pair.Writer.ExecContext(ctx, "INSERT INTO accounts (id) VALUES ('acc-a')"); err != nil {
		t.Fatal(err)
	}
	if _, err := pair.Writer.ExecContext(ctx, "INSERT INTO products (account_id, id, descricao) VALUES ('acc-a', 100, 'Widget')"); err != nil {
		t.Fatal(err)
	}
	// Reopen through a second handle, as a restart would.
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var descricao string
	if err := reopened.Reader.QueryRowContext(ctx, "SELECT descricao FROM products WHERE account_id = 'acc-a' AND id = 100").Scan(&descricao); err != nil {
		t.Fatal(err)
	}
	if descricao != "Widget" {
		t.Fatalf("descricao = %q, want %q", descricao, "Widget")
	}
	var foreignKeys string
	if err := reopened.Writer.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if foreignKeys != "1" {
		t.Fatalf("foreign_keys = %s, want enforcement on", foreignKeys)
	}
}

func TestOpenPartialSchemaErrors(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "replica.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, "CREATE TABLE products (account_id TEXT, id INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, path); err == nil {
		t.Fatal("Open accepted a database with only some replica tables")
	} else if !strings.Contains(err.Error(), "partial") {
		t.Fatalf("error %q does not name the partial state", err)
	}
}
