package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// TestReadsAreNotBlockedByTheWriter is the property agents depend on: while a
// sync holds the only write connection (here, inside an open write transaction
// that has already changed a row), a lookup still answers at once with the
// last committed data.
func TestReadsAreNotBlockedByTheWriter(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "mirror.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.PutAccount(ctx, "a", "A"); err != nil {
		t.Fatal(err)
	}
	if err = s.Put(ctx, Record{AccountID: "a", Resource: "produtos", RemoteID: "1", Payload: []byte(`{"v":1}`), ObservedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE records SET payload='{"v":2}' WHERE remote_id='1'`); err != nil {
		t.Fatal(err)
	}

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	rec, err := s.Get(readCtx, "a", "produtos", "1")
	if err != nil {
		t.Fatalf("read while the writer is busy: %v", err)
	}
	if string(rec.Payload) != `{"v":1}` {
		t.Fatalf("read %s, want the last committed row", rec.Payload)
	}
	if _, err = s.List(readCtx, "a", "produtos", 10, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = s.GetCoverage(readCtx, "a", "produtos"); err != nil && err != ErrNoCoverage {
		t.Fatal(err)
	}
	if n, err := s.Count(readCtx, "a", "produtos"); err != nil || n != 1 {
		t.Fatalf("count = %d, %v", n, err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("reads took %v while the writer was busy", time.Since(start))
	}
}

// TestReadPoolIsReadOnly: nothing can write through the read side by mistake.
func TestReadPoolIsReadOnly(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "mirror.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.ro.ExecContext(ctx, `INSERT INTO accounts(id,display_name) VALUES('x','X')`); err == nil {
		t.Fatal("the read pool accepted a write")
	}
}
