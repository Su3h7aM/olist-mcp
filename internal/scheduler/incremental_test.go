package scheduler

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/store"
)

func newCoverageDB(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "mirror.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.PutAccount(ctx, "a", "A"); err != nil {
		t.Fatal(err)
	}
	return db
}

// TestTrackedJobReadsOnlyChangesAfterAFullPass walks the whole policy: the
// first pass is full, later ones ask for changes from just before the previous
// pass began, a failed pass changes nothing, and a full pass comes round again
// once the full interval has elapsed.
func TestTrackedJobReadsOnlyChangesAfterAFullPass(t *testing.T) {
	ctx := context.Background()
	db := newCoverageDB(t)
	var sinces []time.Time
	var fail error
	job, err := TrackedJob("a", "produtos", "list", db, time.Hour, func(_ context.Context, since time.Time, _ bool) error {
		sinces = append(sinces, since)
		return fail
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := job.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if !sinces[0].IsZero() {
		t.Fatalf("first pass since = %v, want a full pass", sinces[0])
	}
	first, err := db.GetCoverage(ctx, "a", "produtos")
	if err != nil || first.Cursor == "" {
		t.Fatalf("cursor after first pass = %q, %v", first.Cursor, err)
	}
	last, full := parseCursor(first.Cursor)
	if last.IsZero() || !last.Equal(full) {
		t.Fatalf("a full pass should set both times alike: %q", first.Cursor)
	}

	if err := job.Run(ctx); err != nil {
		t.Fatal(err)
	}
	want := last.Add(-Overlap)
	if got := sinces[1]; got.IsZero() || got.Sub(want).Abs() > time.Second {
		t.Fatalf("second pass since = %v, want about %v", got, want)
	}
	second, _ := db.GetCoverage(ctx, "a", "produtos")
	_, secondFull := parseCursor(second.Cursor)
	if !secondFull.Equal(full) {
		t.Fatalf("a delta pass must not move the full time: %q -> %q", first.Cursor, second.Cursor)
	}

	// A failed pass leaves the cursor, so the next one covers the same ground.
	fail = errors.New("boom")
	if err := job.Run(ctx); !errors.Is(err, fail) {
		t.Fatalf("failure lost: %v", err)
	}
	failed, _ := db.GetCoverage(ctx, "a", "produtos")
	if failed.Cursor != second.Cursor || failed.Status != store.StatusError {
		t.Fatalf("after failure: %+v, want cursor %q and error", failed, second.Cursor)
	}
	fail = nil

	// Age the full pass past the interval: the next pass is full again.
	old := formatCursor(time.Now().Add(-5*time.Minute), time.Now().Add(-2*time.Hour))
	if err := db.UpsertCoverage(ctx, store.Coverage{AccountID: "a", Resource: "produtos", SyncClass: "list", Status: store.StatusComplete, LastSuccessAt: time.Now(), Cursor: old}); err != nil {
		t.Fatal(err)
	}
	if err := job.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if !sinces[len(sinces)-1].IsZero() {
		t.Fatalf("pass after the full interval since = %v, want full", sinces[len(sinces)-1])
	}
}

// TestUnreadableCursorForcesAFullPass: a cursor that does not parse must never
// be trusted to skip records.
func TestUnreadableCursorForcesAFullPass(t *testing.T) {
	ctx := context.Background()
	db := newCoverageDB(t)
	for _, cursor := range []string{"garbage", "last=nope full=nope", "last=2026-10-29T10:00:00Z"} {
		if err := db.UpsertCoverage(ctx, store.Coverage{AccountID: "a", Resource: "produtos", SyncClass: "list", Status: store.StatusComplete, LastSuccessAt: time.Now(), Cursor: cursor}); err != nil {
			t.Fatal(err)
		}
		var since time.Time = time.Now()
		job, _ := TrackedJob("a", "produtos", "list", db, time.Hour, func(_ context.Context, s time.Time, _ bool) error { since = s; return nil })
		if err := job.Run(ctx); err != nil {
			t.Fatal(err)
		}
		if !since.IsZero() {
			t.Fatalf("cursor %q gave a delta pass from %v", cursor, since)
		}
	}
}

func TestTrackedJobRefusesNonPositiveFullInterval(t *testing.T) {
	if _, err := TrackedJob("a", "produtos", "list", newCoverageDB(t), 0, func(context.Context, time.Time, bool) error { return nil }); err == nil {
		t.Fatal("zero full interval accepted")
	}
}

// TestOnlyTheFirstFullPassResumes: resume applies while no full pass has ever
// completed, so an interrupted backfill is finished rather than redone, and
// never after that, or edits in Olist would not be picked up.
func TestOnlyTheFirstFullPassResumes(t *testing.T) {
	ctx := context.Background()
	db := newCoverageDB(t)
	var resumes []bool
	var fail error
	job, _ := TrackedJob("a", "produtos", "list", db, time.Hour, func(_ context.Context, _ time.Time, resume bool) error {
		resumes = append(resumes, resume)
		return fail
	})
	fail = errors.New("killed mid-backfill")
	_ = job.Run(ctx)
	_ = job.Run(ctx) // the retry is still the first full pass
	fail = nil
	if err := job.Run(ctx); err != nil { // completes it
		t.Fatal(err)
	}
	if err := job.Run(ctx); err != nil { // delta
		t.Fatal(err)
	}
	// Age the full pass: a later full pass must not resume.
	old := formatCursor(time.Now().Add(-5*time.Minute), time.Now().Add(-2*time.Hour))
	if err := db.UpsertCoverage(ctx, store.Coverage{AccountID: "a", Resource: "produtos", SyncClass: "list", Status: store.StatusComplete, LastSuccessAt: time.Now(), Cursor: old}); err != nil {
		t.Fatal(err)
	}
	if err := job.Run(ctx); err != nil {
		t.Fatal(err)
	}
	want := []bool{true, true, true, false, false}
	if len(resumes) != len(want) {
		t.Fatalf("resumes = %v", resumes)
	}
	for i := range want {
		if resumes[i] != want[i] {
			t.Fatalf("resumes = %v, want %v", resumes, want)
		}
	}
}
