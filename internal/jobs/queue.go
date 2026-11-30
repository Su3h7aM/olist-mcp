// Package jobs runs durable PostgreSQL jobs for Gateway accounts.
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const cleanupTimeout = 5 * time.Second

// ErrLeaseLost means the worker can no longer commit work for this job.
var ErrLeaseLost = telemetry.NewCause("job lease lost")

// ErrPauseAccount tells the runner to pause the account and release the job.
var ErrPauseAccount = telemetry.NewCause("pause job account")

// DetailKindSuffix marks a job kind that drains details after a list. The
// sync package builds its detail kinds with this suffix; the queue claims a
// due list job before any due detail job, whatever their ready times.
const DetailKindSuffix = "-details"

// Request describes a job. A zero NextRun makes the job ready now.
type Request struct {
	Kind           string
	AccountID      string
	IdempotencyKey string
	Payload        json.RawMessage
	NextRun        time.Time
}

// Job holds the input and the last committed checkpoint for one run.
type Job struct {
	ID         int64
	Kind       string
	AccountID  string
	Payload    json.RawMessage
	Checkpoint json.RawMessage
	Attempts   int
}

// Queue stores jobs in the same database as the Gateway accounts.
type Queue struct {
	pool *pgxpool.Pool
}

func NewQueue(pool *pgxpool.Pool) *Queue {
	return &Queue{pool: pool}
}

// Enqueue returns the original ID for a duplicate, including completed jobs.
// The first request keeps its payload and schedule.
func (q *Queue) Enqueue(ctx context.Context, request Request) (int64, error) {
	return enqueue(ctx, q.pool, request)
}

type queueDB interface {
	executor
	QueryRow(context.Context, string, ...any) pgx.Row
}

func enqueue(ctx context.Context, db queueDB, request Request) (int64, error) {
	var nextRun *time.Time
	if !request.NextRun.IsZero() {
		nextRun = &request.NextRun
	}
	payload := request.Payload
	if payload == nil {
		payload = json.RawMessage("null")
	}
	var id int64
	err := db.QueryRow(ctx, `
		INSERT INTO jobs (kind, account_id, idempotency_key, payload, next_run_at)
		VALUES ($1, $2, $3, $4, COALESCE($5, clock_timestamp()))
		ON CONFLICT (kind, account_id, idempotency_key) DO NOTHING RETURNING id`,
		request.Kind, request.AccountID, request.IdempotencyKey, payload, nextRun).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = db.QueryRow(ctx, `SELECT id FROM jobs WHERE kind=$1 AND account_id=$2 AND idempotency_key=$3`,
			request.Kind, request.AccountID, request.IdempotencyKey).Scan(&id)
	}
	return id, err
}

// WakeExisting brings an existing pending job forward without creating it and
// without taking over a running job. A demand uses it for detail jobs: detail
// rows are born in the list-completion transaction with their transferred
// state, so a demand must never create one.
func (q *Queue) WakeExisting(ctx context.Context, kind, accountID string) (bool, error) {
	tag, err := q.pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp()
 WHERE kind=$1 AND account_id=$2 AND idempotency_key=$1
 AND state='pending' AND attempts=0 AND next_run_at>statement_timestamp()`, kind, accountID)
	return tag.RowsAffected() == 1, err
}

// RestartFailedKind returns an existing dead job of one kind to the queue
// without creating it, and preserves its checkpoint. The scheduler uses it
// for detail jobs: it restarts a failed detail row but never creates one.
func (q *Queue) RestartFailedKind(ctx context.Context, kind, accountID string, next time.Time) error {
	_, err := q.pool.Exec(ctx, `UPDATE jobs SET state='pending',attempts=0,next_run_at=$3
 WHERE kind=$1 AND account_id=$2 AND idempotency_key=$1
 AND state='dead' AND next_run_at<=statement_timestamp()`, kind, accountID, next)
	return err
}

// RestartFailed returns a dead job to the queue and preserves its checkpoint.
func (q *Queue) RestartFailed(ctx context.Context, id int64, next time.Time) error {
	_, err := q.pool.Exec(ctx, `UPDATE jobs SET state='pending',attempts=0,next_run_at=$2
 WHERE id=$1 AND state='dead' AND next_run_at<=statement_timestamp()`, id, next)
	return err
}

// SetPaused blocks new leases for an account until it is resumed. A worker
// that already has a lease may finish or return ErrPauseAccount.
func (q *Queue) SetPaused(ctx context.Context, accountID string, paused bool) error {
	return setPaused(ctx, q.pool, accountID, paused)
}

type executor interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func setPaused(ctx context.Context, db executor, accountID string, paused bool) error {
	if paused {
		_, err := db.Exec(ctx, `INSERT INTO job_pauses (account_id) VALUES ($1) ON CONFLICT DO NOTHING`, accountID)
		return err
	}
	_, err := db.Exec(ctx, `DELETE FROM job_pauses WHERE account_id=$1`, accountID)
	return err
}

type lease struct {
	conn     *pgxpool.Conn
	job      Job
	owner    string
	duration time.Duration
	access   chan struct{}
	done     bool
}

func (q *Queue) claim(ctx context.Context, kinds []string, duration time.Duration) (*lease, error) {
	conn, err := q.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	claim := &lease{conn: conn, owner: rand.Text(), duration: duration, access: make(chan struct{}, 1)}
	var selected bool
	defer func() {
		if !selected {
			claim.close()
		}
	}()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer rollback(tx)

	var dueAt *time.Time
	var afterKind string
	var afterID int64
	var afterDetail *bool
	for {
		var due time.Time
		err := tx.QueryRow(ctx, `
			SELECT id, kind, account_id::text, payload, checkpoint, attempts, ready_at
			FROM jobs
			WHERE kind=ANY($1) AND NOT EXISTS (SELECT FROM job_pauses WHERE account_id=jobs.account_id)
			  AND ready_at <= statement_timestamp()
			  AND ($2::boolean IS NULL OR ((kind LIKE '%'||$6), ready_at, kind, id) > ($2, $3::timestamptz, $5, $4))
			ORDER BY (kind LIKE '%'||$6), ready_at, kind, id LIMIT 1 FOR UPDATE SKIP LOCKED`,
			kinds, afterDetail, dueAt, afterID, afterKind, DetailKindSuffix).
			Scan(&claim.job.ID, &claim.job.Kind, &claim.job.AccountID, &claim.job.Payload, &claim.job.Checkpoint, &claim.job.Attempts, &due)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		// The negative advisory key stays locked while the handler runs, even
		// when the lease expires. A successor can only run after this session ends.
		lockedID := claim.job.ID
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_lock(-$1::bigint)`, lockedID).Scan(&locked); err != nil {
			return nil, err
		}
		if !locked {
			detail := strings.HasSuffix(claim.job.Kind, DetailKindSuffix)
			dueAt, afterKind, afterID, afterDetail = &due, claim.job.Kind, lockedID, &detail
			claim.job.ID = 0
			continue
		}
		break
	}
	if _, err := tx.Exec(ctx, `UPDATE jobs SET state='running', lease_owner=$2,
		lease_expires_at=clock_timestamp() + ($3::bigint * interval '1 microsecond') WHERE id=$1`,
		claim.job.ID, claim.owner, duration.Microseconds()); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	selected = true
	return claim, nil
}

func (l *lease) lock(ctx context.Context) error {
	select {
	case l.access <- struct{}{}:
		if err := ctx.Err(); err != nil {
			l.unlock()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *lease) unlock() { <-l.access }

func (l *lease) close() error {
	l.access <- struct{}{}
	conn := l.conn
	l.conn = nil
	l.unlock()
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if l.job.ID != 0 {
		if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock(-$1::bigint)`, l.job.ID); err != nil {
			_ = conn.Hijack().Close(ctx)
			return telemetry.WrapCause("unlock job lease", err)
		}
	}
	conn.Release()
	return nil
}

func rollback(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	_ = tx.Rollback(ctx)
}

func (l *lease) heartbeat(ctx context.Context) error {
	select {
	case l.access <- struct{}{}:
		defer l.unlock()
	default:
		return nil
	}
	if l.done {
		return nil
	}
	tag, err := l.conn.Exec(ctx, `UPDATE jobs SET
		lease_expires_at=clock_timestamp() + ($3::bigint * interval '1 microsecond')
		WHERE id=$1 AND lease_owner=$2 AND lease_expires_at > clock_timestamp()`, l.job.ID, l.owner, l.duration.Microseconds())
	return checkLease(tag, err)
}

func checkLease(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (l *lease) release(ctx context.Context, pool *pgxpool.Pool) error {
	const sql = `UPDATE jobs SET state='pending', lease_owner=NULL, lease_expires_at=NULL WHERE id=$1 AND lease_owner=$2`
	select {
	case l.access <- struct{}{}:
		if l.done {
			l.unlock()
			return nil
		}
		if l.conn != nil {
			if _, err := l.conn.Exec(ctx, sql, l.job.ID, l.owner); err == nil {
				l.done = true
				l.unlock()
				return nil
			}
		}
		l.unlock()
	default:
	}
	// A canceled checkpoint can make the owner's connection unusable. The
	// owner token still fences the release when it uses another connection.
	_, err := pool.Exec(ctx, sql, l.job.ID, l.owner)
	return err
}

func (l *lease) finish(ctx context.Context, result error, config Config) error {
	if err := l.lock(ctx); err != nil {
		return err
	}
	defer l.unlock()
	if l.done {
		return nil
	}
	if result == nil {
		if err := l.record(ctx, l.conn, Progress{Done: true}); err != nil {
			return err
		}
		l.done = true
		return nil
	}
	tx, err := l.conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollback(tx)
	pause := errors.Is(result, ErrPauseAccount)
	if pause {
		if err := setPaused(ctx, tx, l.job.AccountID, true); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `
		WITH outcome AS (
		    SELECT $3::boolean AND lease_expires_at > clock_timestamp()
		        AND NOT EXISTS (SELECT FROM job_pauses WHERE account_id=$4) AS failed
		    FROM jobs WHERE id=$1
		)
		UPDATE jobs SET
		    state=CASE WHEN failed AND attempts+1 >= $5 THEN 'dead' ELSE 'pending' END,
		    attempts=CASE WHEN failed THEN attempts+1 ELSE attempts END,
		    next_run_at=CASE WHEN failed THEN clock_timestamp() + ($6::bigint * interval '1 microsecond') ELSE next_run_at END,
		    last_error=CASE WHEN failed THEN $7 ELSE last_error END,
		    lease_owner=NULL, lease_expires_at=NULL
	FROM outcome WHERE id=$1 AND lease_owner=$2`, l.job.ID, l.owner, !pause, l.job.AccountID,
		config.MaxAttempts, config.backoff(l.job.Attempts).Microseconds(), failureReason(result))
	if err := checkLease(tag, err); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return telemetry.WrapCause("commit job result", err)
	}
	l.done = true
	return nil
}

func failureReason(err error) string {
	if reason := telemetry.CauseText(err); reason != "" {
		return reason
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "handler deadline exceeded"
	case errors.Is(err, context.Canceled):
		return "handler canceled"
	default:
		return "handler failed"
	}
}

// RequestRun brings a pending job forward without resetting its checkpoint or
// taking over a running job.
func (q *Queue) RequestRun(ctx context.Context, request Request) error {
	return requestRun(ctx, q.pool, request)
}

// RequestRunTx commits a demand and its queue wake in one transaction.
func RequestRunTx(ctx context.Context, tx Tx, request Request) error {
	return requestRun(ctx, tx, request)
}

func requestRun(ctx context.Context, db queueDB, request Request) error {
	id, err := enqueue(ctx, db, request)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp()
 WHERE id=$1 AND state='pending' AND attempts=0 AND next_run_at>statement_timestamp()`, id)
	return err
}
