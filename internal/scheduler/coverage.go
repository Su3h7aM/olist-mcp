package scheduler

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/store"
)

type CoverageStore interface {
	UpsertCoverage(context.Context, store.Coverage) error
	GetCoverage(context.Context, string, string) (store.Coverage, error)
}

const (
	// FullEvery is how often a job reconciles everything instead of reading
	// only what changed. Olist's change filter cannot report a deletion or an
	// edit it did not timestamp, so a periodic full pass bounds how long any
	// such drift survives.
	FullEvery = 24 * time.Hour
	// Overlap is subtracted from the last run's start when asking Olist for
	// changes, so a record edited while that run was reading is read again.
	Overlap = time.Hour
)

// Pass is one pass of a job. A zero since means a full pass; otherwise the job
// reads only records Olist reports as changed at or after Since.
//
// resume is true only for a full pass when no full pass has ever completed:
// whatever the mirror already holds then came from an interrupted first
// backfill, and the job may keep it instead of fetching it again.
type Pass func(ctx context.Context, since time.Time, resume bool) error

// TrackedJob records partial before running and complete only after a clean
// return. On failure, it retains the last successful time and records error.
//
// The coverage cursor keeps the start of the last successful pass and of the
// last successful full pass. The first pass, and any pass at least fullEvery
// after the last full one, is full; the others ask only for changes. A failed
// or interrupted pass leaves the cursor alone, so the next one covers the same
// ground again.
func TrackedJob(account, resource, class string, db CoverageStore, fullEvery time.Duration, run Pass) (Job, error) {
	if account == "" || resource == "" || class == "" || db == nil || run == nil || fullEvery <= 0 {
		return Job{}, errors.New("account, resource, class, store, full interval and job are required")
	}
	return Job{Name: resource, Run: func(ctx context.Context) error {
		started := time.Now().UTC()
		prev, err := db.GetCoverage(ctx, account, resource)
		if err != nil && !errors.Is(err, store.ErrNoCoverage) {
			return err
		}
		last, lastFull := parseCursor(prev.Cursor)
		var since time.Time
		full := last.IsZero() || lastFull.IsZero() || started.Sub(lastFull) >= fullEvery
		if !full {
			since = last.Add(-Overlap)
		}

		row := store.Coverage{AccountID: account, Resource: resource, SyncClass: class, Status: store.StatusPartial, Cursor: prev.Cursor}
		if err := db.UpsertCoverage(ctx, row); err != nil {
			return err
		}
		runErr := run(ctx, since, full && lastFull.IsZero())
		// Preserve the outcome on shutdown, but do not wait indefinitely for SQLite.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if runErr != nil {
			row.Status = store.StatusError
		} else {
			row.Status = store.StatusComplete
			row.LastSuccessAt = time.Now().UTC()
			if full {
				lastFull = started
			}
			row.Cursor = formatCursor(started, lastFull)
		}
		return errors.Join(runErr, db.UpsertCoverage(saveCtx, row))
	}}, nil
}

// formatCursor encodes the two pass start times as "last=<time> full=<time>".
func formatCursor(last, full time.Time) string {
	return "last=" + last.UTC().Format(time.RFC3339Nano) + " full=" + full.UTC().Format(time.RFC3339Nano)
}

// parseCursor reads what formatCursor wrote. Anything unreadable yields zero
// times, which makes the next pass a full one.
func parseCursor(cursor string) (last, full time.Time) {
	for _, field := range strings.Fields(cursor) {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return time.Time{}, time.Time{}
		}
		switch key {
		case "last":
			last = t
		case "full":
			full = t
		}
	}
	return last, full
}
