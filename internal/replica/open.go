package replica

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

// Open opens the SQLite database at path with the settings the replica
// needs and ensures the schema is installed. It is the only way the daemon
// opens replica.db: one connection (writes serialize and foreign keys stay
// on), WAL mode, and a 5s busy timeout like the mirror store.
//
// The schema references accounts(id) but never creates it: that table comes
// from the mirror migrations, which live in a separate database file. The
// replica carries its own minimal accounts stand-in so its composite
// foreign keys resolve; without it every account-scoped insert fails with
// "no such table: main.accounts".
//
// When no replica table exists the schema is applied; when every table in
// TableNames exists the database is returned as is; a database with only
// some of the tables is closed and refused, naming the missing tables, so
// a half-applied schema is never silently extended.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("replica: open: %w", err)
	}
	db.SetMaxOpenConns(1)
	fail := func(err error) (*sql.DB, error) {
		_ = db.Close()
		return nil, err
	}
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		return fail(fmt.Errorf("replica: enable foreign keys: %w", err))
	}
	if _, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		return fail(fmt.Errorf("replica: journal mode: %w", err))
	}
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout = 5000"); err != nil {
		return fail(fmt.Errorf("replica: busy timeout: %w", err))
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS accounts (id TEXT PRIMARY KEY)"); err != nil {
		return fail(fmt.Errorf("replica: create accounts: %w", err))
	}
	names := TableNames()
	placeholders := make([]string, len(names))
	args := make([]any, len(names))
	for position, name := range names {
		placeholders[position] = "?"
		args[position] = name
	}
	query := "SELECT name FROM sqlite_master WHERE type = 'table' AND name IN (" +
		strings.Join(placeholders, ", ") + ")"
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return fail(fmt.Errorf("replica: inspect schema: %w", err))
	}
	present := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return fail(fmt.Errorf("replica: inspect schema: %w", err))
		}
		present[name] = true
	}
	if err := rows.Close(); err != nil {
		return fail(fmt.Errorf("replica: inspect schema: %w", err))
	}
	if len(present) == 0 {
		if err := Apply(ctx, db); err != nil {
			return fail(err)
		}
		return db, nil
	}
	if len(present) == len(names) {
		return db, nil
	}
	var missing []string
	for _, name := range names {
		if !present[name] {
			missing = append(missing, name)
		}
	}
	return fail(fmt.Errorf("replica: partial schema: %d of %d tables exist, missing %s", len(present), len(names), strings.Join(missing, ", ")))
}
