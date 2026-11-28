package jobs

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"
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
}

// Save commits data and progress together. The write callback can be nil. Use
// it for short database operations and make external calls before Save.
func (w *Work) Save(progress Progress, write func(context.Context, Tx) error) error {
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
	if write != nil {
		if err := write(ctx, writeTx{tx}); err != nil {
			return err
		}
	}
	if err := l.record(ctx, tx, progress.Checkpoint, progress.Done); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit job checkpoint: %w", err)
	}
	l.done = progress.Done
	return nil
}

func (l *lease) record(ctx context.Context, db executor, checkpoint json.RawMessage, done bool) error {
	tag, err := db.Exec(ctx, `UPDATE jobs SET
	    checkpoint=COALESCE($3::jsonb, checkpoint),
	    state=CASE WHEN $4 THEN 'done' ELSE state END,
	    lease_owner=CASE WHEN $4 THEN NULL ELSE lease_owner END,
	    lease_expires_at=CASE WHEN $4 THEN NULL ELSE clock_timestamp() + ($5::bigint * interval '1 microsecond') END,
	    last_error=CASE WHEN $4 THEN '' ELSE last_error END
	WHERE id=$1 AND lease_owner=$2 AND lease_expires_at > clock_timestamp()`,
		l.job.ID, l.owner, checkpoint, done, l.duration.Microseconds())
	return checkLease(tag, err)
}
