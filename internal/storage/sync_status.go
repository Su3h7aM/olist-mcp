package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/advisory"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// Coverage is how far the replica of one resource of one account got.
type Coverage struct {
	AccountID, Resource string
	InitialLoadDone     bool
	ListReady           bool
	// ListObservedAt is when the last complete list observation ended.
	ListObservedAt *time.Time
	// Lag is how long the last complete list observation took.
	Lag *time.Duration
	// LastError is the failure recorded since that cycle; empty when none.
	LastError string
	// DependencyUnavailable is true if a separate read recorded a refusal.
	DependencyUnavailable bool
}

// ReplicaCoverage lists the coverage of every account and resource that the
// sync started.
func (s *Store) ReplicaCoverage(ctx context.Context) ([]Coverage, error) {
	rows, err := s.pool.Query(ctx, `SELECT account_id::text,resource,coalesce(initial_load_done,false),list_observed_at,lag,
 coalesce(last_error,''),list_revision IS NOT NULL,probes.account_id IS NOT NULL
 FROM replica_coverage FULL JOIN (SELECT DISTINCT account_id,resource FROM replica_dependency_probes) probes USING (account_id,resource)
 ORDER BY account_id,resource`)
	if err != nil {
		return nil, fmt.Errorf("list replica coverage: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Coverage, error) {
		var coverage Coverage
		err := row.Scan(&coverage.AccountID, &coverage.Resource, &coverage.InitialLoadDone,
			&coverage.ListObservedAt, &coverage.Lag, &coverage.LastError, &coverage.ListReady, &coverage.DependencyUnavailable)
		return coverage, err
	})
}

// ErrSyncNotUnavailable means the resource cannot be retried in its current state.
var ErrSyncNotUnavailable = errors.New("sync resource is no longer available for retry")

// RetryUnavailableResource clears the refusal and brings scheduled jobs forward.
func (s *Store) RetryUnavailableResource(ctx context.Context, slug, resource string, kinds []string, event AuditEvent) error {
	return s.audited(ctx, event, func(tx pgx.Tx, event *AuditEvent) error {
		var account string
		err := tx.QueryRow(ctx, `SELECT id::text FROM accounts WHERE slug=$1`, slug).Scan(&account)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// A worker must finish recording its response before the retry can clear it.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,hashtext($2))`, advisory.JobAccount, account); err != nil {
			return err
		}
		var status accounts.Status
		var paused bool
		if err := tx.QueryRow(ctx, `SELECT status, EXISTS (SELECT FROM job_pauses WHERE account_id=$1) FROM accounts WHERE id=$1 FOR UPDATE`, account).Scan(&status, &paused); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if status != accounts.StatusActive || paused {
			return ErrSyncNotUnavailable
		}
		coverage, err := tx.Exec(ctx, `UPDATE replica_coverage SET last_error=NULL
 WHERE account_id=$1 AND resource=$2 AND last_error=$3`, account, resource, jobs.ResourceUnavailableReason)
		if err != nil {
			return err
		}
		probes, err := tx.Exec(ctx, `DELETE FROM replica_dependency_probes WHERE account_id=$1 AND resource=$2`, account, resource)
		if err != nil {
			return err
		}
		reset, err := tx.Exec(ctx, `UPDATE jobs SET state='pending',next_run_at=statement_timestamp(),attempts=0,last_error='',
 lease_owner=NULL,lease_expires_at=NULL WHERE account_id=$1 AND kind=ANY($2) AND idempotency_key=kind
 AND ($3 OR EXISTS (SELECT FROM jobs refused WHERE refused.account_id=$1 AND refused.kind=ANY($2)
 AND refused.idempotency_key=refused.kind AND refused.last_error=$4))`, account, kinds, coverage.RowsAffected()+probes.RowsAffected() > 0, jobs.ResourceUnavailableReason)
		if err != nil {
			return err
		}
		if coverage.RowsAffected()+probes.RowsAffected()+reset.RowsAffected() == 0 {
			return ErrSyncNotUnavailable
		}
		event.Target = account
		return nil
	})
}

// PausedAccounts returns the IDs of the accounts whose jobs are paused.
func (s *Store) PausedAccounts(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT account_id::text FROM job_pauses")
	if err != nil {
		return nil, fmt.Errorf("list paused accounts: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SyncJob is the saved state of the scheduled sync job of one kind and account.
type SyncJob struct {
	AccountID, Kind string
	// Checkpoint is nil before the first saved step.
	Checkpoint []byte
	// Dead is true while the job used all its attempts and waits for the
	// scheduler to start it again.
	Dead bool
	// LastError is the fixed words of the job runner for the last failed
	// attempt; empty after a saved step.
	LastError string
}

// SyncJobs lists the scheduled jobs. The scheduled job of a kind has the kind
// as its idempotency key.
func (s *Store) SyncJobs(ctx context.Context) ([]SyncJob, error) {
	rows, err := s.pool.Query(ctx, `SELECT account_id::text,kind,checkpoint,state='dead',last_error FROM jobs
 WHERE idempotency_key=kind`)
	if err != nil {
		return nil, fmt.Errorf("list sync jobs: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SyncJob])
}

// ReplicaCount counts the records of one resource of one account that the
// replica holds.
type ReplicaCount struct {
	AccountID, Resource string
	// Records are all records. Listed are those that a list of the resource
	// gave, and Pending those of them whose detail is not loaded.
	Records, Listed, Pending int64
	OldestDetailCheck        *time.Time
	// OldestPending is when the pending record that waits longest started to
	// wait; nil when none is pending.
	OldestPending *time.Time
	// Backoff is the number of records that wait to retry after a failure.
	Backoff int64
}

// ReplicaCounts counts the records of every account and synced resource.
func (s *Store) ReplicaCounts(ctx context.Context) ([]ReplicaCount, error) {
	var queries []string
	var names []any
	for i, resource := range replica.SyncedResources() {
		pending, oldest, waiting := "0::bigint", "NULL::timestamptz", "NULL::timestamptz"
		if resource.HasDetailStage() {
			pending = "count(*) FILTER (WHERE " + replica.PendingListDetail + ")"
			oldest = "min(detail_checked_at) FILTER (WHERE list_item IS NOT NULL)"
			waiting = "min(detail_pending_at) FILTER (WHERE " + replica.PendingListDetail + ")"
		}
		queries = append(queries, fmt.Sprintf(`SELECT account_id::text,$%d::text,count(*),count(list_item),
 %s,%s,%s,count(*) FILTER (WHERE EXISTS (SELECT FROM replica_row_failures f WHERE f.account_id=detail_row.account_id
 AND f.olist_id=detail_row.olist_id AND f.resource=$%d AND f.retry_at>statement_timestamp())) FROM %s AS detail_row
 WHERE deleted_at IS NULL AND missed_scans=0 GROUP BY account_id`, i+1, pending, oldest, waiting, i+1, resource.Table()))
		names = append(names, resource.Name)
	}
	rows, err := s.pool.Query(ctx, strings.Join(queries, " UNION ALL "), names...)
	if err != nil {
		return nil, fmt.Errorf("count replica records: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ReplicaCount])
}

// ReplicaLoadedSince counts the listed records of a resource that the sync saved
// since a time: all of them, or only those whose detail is loaded.
func (s *Store) ReplicaLoadedSince(ctx context.Context, accountID string, resource replica.Resource, detailed bool, since time.Time) (int64, error) {
	var count int64
	timestamp, pending := "synced_at", ""
	if detailed && resource.HasDetailStage() {
		timestamp, pending = "detail_checked_at", " AND NOT detail_pending"
	}
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM `+resource.Table()+`
 WHERE account_id=$1 AND deleted_at IS NULL AND list_item IS NOT NULL AND `+timestamp+`>=$2`+pending, accountID, since).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count loaded replica records: %w", err)
	}
	return count, nil
}
