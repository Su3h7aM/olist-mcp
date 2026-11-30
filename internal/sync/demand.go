package sync

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// RequestList brings a queued observation forward and estimates when it can finish.
//
// A demand never pulls a list start earlier than half the resource interval
// after its last completion (the schedule.go gap applies to demand too), so
// a polling client cannot hold the list due for ever. When the list is fresh
// but details are pending, the demand wakes the detail job instead of the
// list: the client waits for details, not for a list.
func RequestList(ctx context.Context, pool *pgxpool.Pool, account string, resource replica.Resource, now func() time.Time) (time.Duration, error) {
	kind := JobKind(resource)
	if kind == "" {
		return defaultListEstimate, nil
	}
	t := now()
	if resource.HasDetailStage() {
		ready, err := resource.DetailsReady(ctx, pool, account)
		if err != nil {
			return 0, err
		}
		if !ready {
			detailKind := DetailJobKind(resource)
			if _, err := jobs.NewQueue(pool).WakeExisting(ctx, detailKind, account); err != nil {
				return 0, err
			}
			fresh, err := listFresh(ctx, pool, account, resource, t)
			if err != nil {
				return 0, err
			}
			if fresh {
				return detailRetryDelay(ctx, pool, account, detailKind, t)
			}
		}
	}
	if err := jobs.NewQueue(pool).RequestRun(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind}); err != nil {
		return 0, err
	}
	if err := holdListGap(ctx, pool, account, resource, kind, t); err != nil {
		return 0, err
	}
	var next time.Time
	var checkpoint []byte
	var attempts int
	var duration *time.Duration
	err := pool.QueryRow(ctx, `SELECT j.next_run_at,j.checkpoint,j.attempts,c.lag
 FROM jobs j LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$3
 WHERE j.account_id=$1 AND j.kind=$2 AND j.idempotency_key=j.kind`,
		account, kind, resource.Name).Scan(&next, &checkpoint, &attempts, &duration)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	var state Checkpoint
	if checkpoint != nil {
		if err := json.Unmarshal(checkpoint, &state); err != nil {
			return 0, err
		}
	}
	return listRetryDelay(now(), next, state, attempts, duration), nil
}

// RequestCollection schedules the parent detail when its embedded collection
// still lacks proof. A concurrent successful observation wins the update.
func RequestCollection(ctx context.Context, pool *pgxpool.Pool, account string, child replica.Resource, parentID int64, now func() time.Time) (time.Duration, error) {
	spec, ok := replica.ResourceByName(child.Name)
	if !ok || spec.Resource != child || !spec.ReadListFromParent {
		return 0, errors.New("invalid collection demand")
	}
	parent, ok := replica.ResourceByName(spec.Parent.Name)
	collection, owned := parent.Collection(child)
	if !ok || !owned {
		return 0, errors.New("missing collection owner")
	}
	pending := pgx.Identifier{collection.ObservationColumn("pending")}.Sanitize()
	checkedAt := pgx.Identifier{collection.ObservationColumn("checked_at")}.Sanitize()
	at := now()
	// A detail that returned no array keeps its normal refresh interval.
	due := at.Add(-parent.Detail.Refresh.Interval)
	tag, err := pool.Exec(ctx, `UPDATE `+parent.Table()+` SET `+pending+`=true
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL AND missed_scans=0 AND `+checkedAt+` IS NULL
 AND (detail_checked_at IS NULL OR detail_checked_at <= $3 OR detail_pending OR `+pending+`)`, account, parentID, due)
	if err != nil {
		return 0, err
	}
	kind := DetailJobKind(parent.Resource)
	if tag.RowsAffected() != 0 {
		if _, err := jobs.NewQueue(pool).WakeExisting(ctx, kind, account); err != nil {
			return 0, err
		}
	}
	return detailRetryDelay(ctx, pool, account, kind, at)
}

// listFresh reports whether the last complete list observation still answers
// reads, by the same rule the read path uses.
func listFresh(ctx context.Context, pool *pgxpool.Pool, account string, resource replica.Resource, t time.Time) (bool, error) {
	var observed *time.Time
	err := pool.QueryRow(ctx, `SELECT list_observed_at FROM replica_coverage
 WHERE account_id=$1 AND resource=$2`, account, resource.Name).Scan(&observed)
	if errors.Is(err, pgx.ErrNoRows) || observed == nil || observed.IsZero() {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, fresh := resource.Freshness(t, true, observed, nil)
	return fresh, nil
}

// holdListGap keeps a demanded list start out of the post-completion gap: the
// next start stays at least half the resource interval after the last
// completion. The completion time is stored by the database; the comparison
// runs in the caller clock, which matches in production.
func holdListGap(ctx context.Context, pool *pgxpool.Pool, account string, resource replica.Resource, kind string, t time.Time) error {
	if resource.Interval <= 0 {
		return nil
	}
	var completed *time.Time
	err := pool.QueryRow(ctx, `SELECT last_sync FROM replica_coverage
 WHERE account_id=$1 AND resource=$2`, account, resource.Name).Scan(&completed)
	if errors.Is(err, pgx.ErrNoRows) || completed == nil || completed.IsZero() {
		return nil
	}
	if err != nil {
		return err
	}
	earliest := completed.Add(resource.Interval / 2)
	if !t.Before(earliest) {
		return nil
	}
	_, err = pool.Exec(ctx, `UPDATE jobs SET next_run_at=$3
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2
 AND state='pending' AND attempts=0 AND next_run_at<$3`, account, kind, earliest)
	return err
}

const defaultDetailEstimate = 5 * time.Second

// detailRetryDelay estimates when pending details can arrive: the wait until
// the detail job is due plus one bounded batch, so a polling client spaces
// its retries instead of waking the list on every poll.
func detailRetryDelay(ctx context.Context, pool *pgxpool.Pool, account, detailKind string, t time.Time) (time.Duration, error) {
	const maxDelay = time.Minute
	var next time.Time
	err := pool.QueryRow(ctx, `SELECT next_run_at FROM jobs
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, account, detailKind).Scan(&next)
	if errors.Is(err, pgx.ErrNoRows) {
		return defaultDetailEstimate, nil
	}
	if err != nil {
		return 0, err
	}
	wait := min(maxDelay, max(0, next.Sub(t)))
	return min(maxDelay, wait+defaultDetailEstimate), nil
}
