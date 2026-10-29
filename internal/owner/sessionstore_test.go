package owner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func openTestSessions(t *testing.T) (*Sessions, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "control.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	s, err := OpenSessions(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return s, db
}

func testCSRF(fill byte) []byte {
	csrf := make([]byte, 32)
	for i := range csrf {
		csrf[i] = fill + byte(i)
	}
	return csrf
}

func rowCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM owner_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSessionsPutGetRoundTrip(t *testing.T) {
	s, _ := openTestSessions(t)
	ctx := context.Background()
	csrf := testCSRF(0)
	expires := time.Now().Add(time.Hour).UTC()
	if err := s.Put(ctx, "round-trip-id", csrf, expires); err != nil {
		t.Fatal(err)
	}
	gotCSRF, gotExp, err := s.Get(ctx, "round-trip-id")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotCSRF, csrf) {
		t.Fatalf("csrf mismatch: got %x want %x", gotCSRF, csrf)
	}
	wantExp, err := time.Parse(time.RFC3339Nano, expires.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	if !gotExp.Equal(wantExp) {
		t.Fatalf("expiry mismatch: got %v want %v", gotExp, wantExp)
	}
}

func TestSessionsStoresHashNotRawID(t *testing.T) {
	s, db := openTestSessions(t)
	ctx := context.Background()
	id := "super-secret-session-id"
	if err := s.Put(ctx, id, testCSRF(1), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.QueryRow(`SELECT session_hash FROM owner_sessions`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(id))
	want := hex.EncodeToString(sum[:])
	if stored != want {
		t.Fatalf("stored hash mismatch: got %q want %q", stored, want)
	}
	if stored == id {
		t.Fatal("raw session ID stored in table")
	}
}

func TestSessionsGetUnknown(t *testing.T) {
	s, _ := openTestSessions(t)
	if _, _, err := s.Get(context.Background(), "no-such-session"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("got %v, want ErrUnauthenticated", err)
	}
}

func TestSessionsGetExpiredRemovesRow(t *testing.T) {
	s, db := openTestSessions(t)
	ctx := context.Background()
	id := "expired-session"
	if err := s.Put(ctx, id, testCSRF(2), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(id))
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(`UPDATE owner_sessions SET expires_at=? WHERE session_hash=?`, past, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, id); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("got %v, want ErrUnauthenticated", err)
	}
	if n := rowCount(t, db); n != 0 {
		t.Fatalf("expired row not removed: %d rows remain", n)
	}
}

func TestSessionsDeleteTwice(t *testing.T) {
	s, _ := openTestSessions(t)
	ctx := context.Background()
	if err := s.Put(ctx, "delete-me", testCSRF(3), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "delete-me"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, "delete-me"); err != nil {
		t.Fatalf("second delete: %v", err)
	}
	if _, _, err := s.Get(ctx, "delete-me"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("got %v, want ErrUnauthenticated", err)
	}
}

func TestSessionsCountIgnoresExpired(t *testing.T) {
	s, db := openTestSessions(t)
	ctx := context.Background()
	now := time.Now()
	if err := s.Put(ctx, "live-1", testCSRF(4), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "live-2", testCSRF(5), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("dead-1"))
	past := now.Add(-time.Minute).UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(`INSERT INTO owner_sessions(session_hash, csrf, expires_at) VALUES(?,?,?)`, hex.EncodeToString(sum[:]), testCSRF(6), past); err != nil {
		t.Fatal(err)
	}
	n, err := s.Count(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("got count %d, want 2", n)
	}
}

func TestSessionsDeleteExpired(t *testing.T) {
	s, db := openTestSessions(t)
	ctx := context.Background()
	now := time.Now()
	if err := s.Put(ctx, "live-a", testCSRF(7), now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(ctx, "live-b", testCSRF(8), now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"dead-a", "dead-b"} {
		sum := sha256.Sum256([]byte(id))
		past := now.Add(-time.Duration(i+1) * time.Minute).UTC().Format(time.RFC3339Nano)
		if _, err := db.Exec(`INSERT INTO owner_sessions(session_hash, csrf, expires_at) VALUES(?,?,?)`, hex.EncodeToString(sum[:]), testCSRF(byte(9+i)), past); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := s.DeleteExpired(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("got removed %d, want 2", removed)
	}
	n, err := s.Count(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("got live count %d, want 2", n)
	}
	if _, _, err := s.Get(ctx, "live-a"); err != nil {
		t.Fatalf("live row missing after DeleteExpired: %v", err)
	}
	removed, err = s.DeleteExpired(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 0 {
		t.Fatalf("second sweep removed %d, want 0", removed)
	}
}

func TestSessionsPutReplaces(t *testing.T) {
	s, _ := openTestSessions(t)
	ctx := context.Background()
	if err := s.Put(ctx, "replace-me", testCSRF(10), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	newCSRF := testCSRF(40)
	newExp := time.Now().Add(3 * time.Hour)
	if err := s.Put(ctx, "replace-me", newCSRF, newExp); err != nil {
		t.Fatal(err)
	}
	gotCSRF, gotExp, err := s.Get(ctx, "replace-me")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotCSRF, newCSRF) {
		t.Fatal("replacement csrf not stored")
	}
	wantExp, err := time.Parse(time.RFC3339Nano, newExp.UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	if !gotExp.Equal(wantExp) {
		t.Fatalf("replacement expiry mismatch: got %v want %v", gotExp, wantExp)
	}
}

func TestSessionsPutValidation(t *testing.T) {
	s, _ := openTestSessions(t)
	ctx := context.Background()
	future := time.Now().Add(time.Hour)
	cases := map[string]struct {
		id      string
		csrf    []byte
		expires time.Time
	}{
		"empty id":       {id: "", csrf: testCSRF(0), expires: future},
		"oversized id":   {id: strings.Repeat("x", 129), csrf: testCSRF(0), expires: future},
		"nil csrf":       {id: "valid-id", csrf: nil, expires: future},
		"short csrf":     {id: "valid-id", csrf: make([]byte, 31), expires: future},
		"long csrf":      {id: "valid-id", csrf: make([]byte, 33), expires: future},
		"past expiry":    {id: "valid-id", csrf: testCSRF(0), expires: time.Now().Add(-time.Minute)},
		"present expiry": {id: "valid-id", csrf: testCSRF(0), expires: time.Now()},
	}
	for name, c := range cases {
		if err := s.Put(ctx, c.id, c.csrf, c.expires); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}
	if err := s.Put(ctx, strings.Repeat("y", 128), testCSRF(0), future); err != nil {
		t.Errorf("128-byte id should be accepted: %v", err)
	}
}

func TestSessionsOpenNilDB(t *testing.T) {
	if _, err := OpenSessions(context.Background(), nil); err == nil {
		t.Fatal("expected error for nil db, got nil")
	}
}

func TestSessionsClosedDBErrorHidesID(t *testing.T) {
	s, db := openTestSessions(t)
	ctx := context.Background()
	id := "distinctive-closed-db-session-zz9"
	if err := s.Put(ctx, id, testCSRF(11), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	_, _, err := s.Get(ctx, id)
	if err == nil {
		t.Fatal("expected error from closed database, got nil")
	}
	if strings.Contains(err.Error(), id) {
		t.Fatalf("error leaks session ID: %v", err)
	}
}
