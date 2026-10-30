package replicasync

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/timestamp"
	_ "modernc.org/sqlite"
)

func openProgressDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "progress.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	const schema = `CREATE TABLE sync_progress (
		account_id     TEXT NOT NULL,
		endpoint       TEXT NOT NULL,
		stage          INTEGER,
		state          TEXT NOT NULL CHECK (state IN ('pending', 'running', 'paused', 'done', 'error')),
		expected_total INTEGER,
		rows_done      INTEGER NOT NULL DEFAULT 0,
		stubs_pending  INTEGER NOT NULL DEFAULT 0,
		last_success_at TEXT,
		last_error     TEXT,
		next_attempt_at TEXT,
		updated_at     TEXT,
		PRIMARY KEY (account_id, endpoint)
	)`
	if _, err := db.ExecContext(context.Background(), schema); err != nil {
		t.Fatal(err)
	}
	return db
}

// A failed endpoint that later completes must not carry its old error: the
// running and done transitions clear last_error and next_attempt_at.
func TestDonePassClearsStaleError(t *testing.T) {
	ctx := context.Background()
	db := openProgressDB(t)
	endpoint := Endpoint{Name: "contact_types", Stage: 1}

	if err := progressMarkRunning(ctx, db, "acc-a", endpoint, timestamp.Format(time.Now())); err != nil {
		t.Fatal(err)
	}
	if err := progressMarkError(ctx, db, "acc-a", endpoint, 3, "account requires reauthorization", timestamp.Format(time.Now().Add(time.Hour)), timestamp.Format(time.Now())); err != nil {
		t.Fatal(err)
	}
	if err := progressMarkRunning(ctx, db, "acc-a", endpoint, timestamp.Format(time.Now())); err != nil {
		t.Fatal(err)
	}
	var state string
	var lastErr, nextAttempt sql.NullString
	if err := db.QueryRowContext(ctx, `SELECT state, last_error, next_attempt_at FROM sync_progress WHERE account_id = ? AND endpoint = ?`, "acc-a", endpoint.Name).Scan(&state, &lastErr, &nextAttempt); err != nil {
		t.Fatal(err)
	}
	if state != "running" || lastErr.Valid || nextAttempt.Valid {
		t.Fatalf("after running: state=%q last_error=%v next_attempt_at=%v, want running with both cleared", state, lastErr, nextAttempt)
	}
	if err := progressMarkDone(ctx, db, "acc-a", endpoint, 10, 10, timestamp.Format(time.Now())); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, `SELECT state, last_error, next_attempt_at FROM sync_progress WHERE account_id = ? AND endpoint = ?`, "acc-a", endpoint.Name).Scan(&state, &lastErr, &nextAttempt); err != nil {
		t.Fatal(err)
	}
	if state != "done" || lastErr.Valid || nextAttempt.Valid {
		t.Fatalf("after done: state=%q last_error=%v next_attempt_at=%v, want done with both cleared", state, lastErr, nextAttempt)
	}
}
