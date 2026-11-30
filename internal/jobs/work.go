package jobs

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Tx lets a handler write data while the runner controls commit and rollback.
type Tx interface {
	executor
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}

type writeTx struct{ Tx }

// Work gives a handler the job and its last durable checkpoint.
type Work struct {
	Job
	ctx   context.Context
	lease *lease
}

// Progress describes what to commit with a handler's writes. A nil Checkpoint
// keeps the previous checkpoint. Done completes the job in the same commit.
type Progress struct {
	Checkpoint json.RawMessage
	Done       bool
	// NextRun returns the job to the queue with the committed checkpoint.
	NextRun time.Time
}

// Save commits data and progress together. The write callback can be nil. Use
// it for short database operations and make external calls before Save.
func (w *Work) Save(progress Progress, write func(context.Context, Tx) error) error {
	if progress.Done && !progress.NextRun.IsZero() {
		return telemetry.NewCause("job cannot complete and reschedule together")
	}
	return w.save(progress, func(ctx context.Context, tx Tx) (json.RawMessage, error) {
		if write != nil {
			if err := write(ctx, tx); err != nil {
				return nil, err
			}
		}
		return progress.Checkpoint, nil
	})
}

// SaveCheckpoint commits a checkpoint derived from the writes in the transaction.
func (w *Work) SaveCheckpoint(next time.Time, write func(context.Context, Tx) (json.RawMessage, error)) error {
	return w.save(Progress{NextRun: next}, write)
}

func (w *Work) save(progress Progress, write func(context.Context, Tx) (json.RawMessage, error)) error {
	return w.SaveDynamic(func(ctx context.Context, tx Tx) (Progress, error) {
		checkpoint, err := write(ctx, tx)
		if err != nil {
			return Progress{}, err
		}
		progress.Checkpoint = checkpoint
		return progress, nil
	})
}

// SaveDynamic commits like Save, but the write callback decides the whole
// progress after its writes, so a handler can set the checkpoint and the
// next run from what the transaction observed.
func (w *Work) SaveDynamic(write func(context.Context, Tx) (Progress, error)) error {
	l := w.lease
	if err := l.lock(w.ctx); err != nil {
		return err
	}
	defer l.unlock()
	if l.done {
		return ErrLeaseLost
	}
	ctx, cancel := context.WithTimeout(w.ctx, l.duration)
	defer cancel()
	tx, err := l.conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(tx)
	progress, err := write(ctx, writeTx{tx})
	if err != nil {
		return err
	}
	if err := l.record(ctx, tx, progress); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return telemetry.WrapCause("commit job checkpoint", err)
	}
	l.done = progress.Done || !progress.NextRun.IsZero()
	return nil
}

func (l *lease) record(ctx context.Context, db executor, progress Progress) error {
	var next *time.Time
	if !progress.NextRun.IsZero() {
		next = &progress.NextRun
	}
	tag, err := db.Exec(ctx, `UPDATE jobs SET
    checkpoint=COALESCE($3::jsonb, checkpoint),
    state=CASE WHEN $4 THEN 'done' WHEN $6::timestamptz IS NOT NULL THEN 'pending' ELSE state END,
    next_run_at=COALESCE($6, next_run_at),
    attempts=CASE WHEN $6 IS NOT NULL THEN 0 ELSE attempts END,
    lease_owner=CASE WHEN $4 OR $6 IS NOT NULL THEN NULL ELSE lease_owner END,
    lease_expires_at=CASE WHEN $4 OR $6 IS NOT NULL THEN NULL ELSE clock_timestamp() + ($5::bigint * interval '1 microsecond') END,
    last_error=CASE WHEN $4 OR $6 IS NOT NULL THEN '' ELSE last_error END
 WHERE id=$1 AND lease_owner=$2 AND lease_expires_at > clock_timestamp()`,
		l.job.ID, l.owner, progress.Checkpoint, progress.Done, l.duration.Microseconds(), next)
	return checkLease(tag, err)
}
