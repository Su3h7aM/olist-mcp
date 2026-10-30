package replica

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// A sync_progress table from before the incremental sync must be refused with
// an explicit recreate message. It must not be extended in place.
func TestApplyRefusesOldSyncProgress(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "CREATE TABLE sync_progress (account_id TEXT NOT NULL, endpoint TEXT NOT NULL, PRIMARY KEY (account_id, endpoint))"); err != nil {
		t.Fatal(err)
	}
	err = Apply(ctx, db)
	if err == nil {
		t.Fatal("Apply accepted an old sync_progress table")
	}
	if !strings.Contains(err.Error(), "recreate the replica database") {
		t.Fatalf("Apply error = %v, want the recreate message", err)
	}
	for _, column := range requiredSyncProgressColumns {
		if !strings.Contains(err.Error(), column) {
			t.Fatalf("Apply error = %v, want missing column %q named", err, column)
		}
	}
}

// A database with no sync_progress table is fresh and must pass the check.
func TestSyncProgressCheckAllowsFreshDatabase(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.SetMaxOpenConns(1)
	if err := checkSyncProgressColumns(ctx, db); err != nil {
		t.Fatalf("fresh database refused: %v", err)
	}
}
