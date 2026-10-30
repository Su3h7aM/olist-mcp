package replica

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"

	_ "modernc.org/sqlite"
)

// ReaderMaxOpenConns is the reader pool size. Sync writes use a separate
// single-connection pool, so a write transaction cannot block MCP reads.
const ReaderMaxOpenConns = 4

// Pair is the replica's two pools over one SQLite file. Writer serializes
// every write. Reader is query_only and serves MCP reads.
type Pair struct {
	Writer *sql.DB
	Reader *sql.DB
}

// Close releases both pools. A nil pool is skipped.
func (p Pair) Close() error {
	var errs []error
	if p.Reader != nil {
		errs = append(errs, p.Reader.Close())
	}
	if p.Writer != nil {
		errs = append(errs, p.Writer.Close())
	}
	return errors.Join(errs...)
}

// Open opens the SQLite database at path with the settings the replica
// needs and ensures the schema is installed. It is the only way the daemon
// opens replica.db: a writer pool of one connection (writes serialize and
// foreign keys stay on), a reader pool of ReaderMaxOpenConns connections
// opened with query_only so it cannot write, WAL mode, and a 5s busy
// timeout like the mirror store.
//
// When no replica table exists the schema is applied through the writer;
// when every table in TableNames exists the pools are returned as is; a
// database with only some of the tables is closed and refused, naming the
// missing tables, so a half-applied schema is never silently extended.
func Open(ctx context.Context, path string) (Pair, error) {
	writer, err := sql.Open("sqlite", sqliteDSN(path, false))
	if err != nil {
		return Pair{}, fmt.Errorf("replica: open: %w", err)
	}
	writer.SetMaxOpenConns(1)
	fail := func(err error) (Pair, error) {
		_ = writer.Close()
		return Pair{}, err
	}
	if err := applyPragmas(ctx, writer, false); err != nil {
		return fail(err)
	}
	if err := ensureSchema(ctx, writer); err != nil {
		return fail(err)
	}
	reader, err := sql.Open("sqlite", sqliteDSN(path, true))
	if err != nil {
		return fail(fmt.Errorf("replica: open reader: %w", err))
	}
	reader.SetMaxOpenConns(ReaderMaxOpenConns)
	if err := applyPragmas(ctx, reader, true); err != nil {
		_ = reader.Close()
		return fail(err)
	}
	return Pair{Writer: writer, Reader: reader}, nil
}

// sqliteDSN sets per-connection pragmas. foreign_keys, busy_timeout and
// query_only are not persistent, so a pooled connection must receive them
// from the DSN rather than from one Exec on the pool.
func sqliteDSN(path string, queryOnly bool) string {
	q := url.Values{}
	q.Set("_foreign_keys", "on")
	q.Set("_busy_timeout", "5000")
	q.Set("_journal_mode", "wal")
	if queryOnly {
		q.Set("_query_only", "on")
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String()
}

func applyPragmas(ctx context.Context, db *sql.DB, queryOnly bool) error {
	if _, err := db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		return fmt.Errorf("replica: enable foreign keys: %w", err)
	}
	// journal_mode is persistent and a write. The writer sets WAL; the
	// reader DSN confirms it before query_only is applied.
	if !queryOnly {
		if _, err := db.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
			return fmt.Errorf("replica: journal mode: %w", err)
		}
	}
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout = 5000"); err != nil {
		return fmt.Errorf("replica: busy timeout: %w", err)
	}
	if queryOnly {
		if _, err := db.ExecContext(ctx, "PRAGMA query_only = ON"); err != nil {
			return fmt.Errorf("replica: query only: %w", err)
		}
	}
	return nil
}

func ensureSchema(ctx context.Context, db *sql.DB) error {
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
		return fmt.Errorf("replica: inspect schema: %w", err)
	}
	present := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			return fmt.Errorf("replica: inspect schema: %w", err)
		}
		present[name] = true
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("replica: inspect schema: %w", err)
	}
	if len(present) == 0 {
		if err := Apply(ctx, db); err != nil {
			return err
		}
		return nil
	}
	if len(present) == len(names) {
		return nil
	}
	var missing []string
	for _, name := range names {
		if !present[name] {
			missing = append(missing, name)
		}
	}
	return fmt.Errorf("replica: partial schema: %d of %d tables exist, missing %s", len(present), len(names), strings.Join(missing, ", "))
}
