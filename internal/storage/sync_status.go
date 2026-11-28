package storage

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// Coverage is how far the replica of one resource of one account got.
type Coverage struct {
	AccountID, Resource string
	InitialLoadDone     bool
	// LastSync is when the last complete sync cycle ended; nil before the
	// first one.
	LastSync *time.Time
	// Lag is the time from the start of that cycle to its end.
	Lag *time.Duration
	// LastError is the failure recorded since that cycle; empty when none.
	LastError string
}

// ReplicaCoverage lists the coverage of every account and resource that the
// sync started.
func (s *Store) ReplicaCoverage(ctx context.Context) ([]Coverage, error) {
	rows, err := s.pool.Query(ctx, `SELECT account_id::text,resource,initial_load_done,last_sync,lag,coalesce(last_error,'')
 FROM replica_coverage ORDER BY account_id,resource`)
	if err != nil {
		return nil, fmt.Errorf("list replica coverage: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Coverage, error) {
		var coverage Coverage
		err := row.Scan(&coverage.AccountID, &coverage.Resource, &coverage.InitialLoadDone,
			&coverage.LastSync, &coverage.Lag, &coverage.LastError)
		return coverage, err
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

// SyncCheckpoint is the saved checkpoint of the scheduled sync job of one kind
// and account.
type SyncCheckpoint struct {
	AccountID, Kind string
	Checkpoint      []byte
}

// SyncCheckpoints lists the checkpoints of the scheduled jobs. The scheduled job
// of a kind has the kind as its idempotency key.
func (s *Store) SyncCheckpoints(ctx context.Context) ([]SyncCheckpoint, error) {
	rows, err := s.pool.Query(ctx, `SELECT account_id::text,kind,checkpoint FROM jobs
 WHERE idempotency_key=kind AND checkpoint IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("list sync checkpoints: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[SyncCheckpoint])
}

// ReplicaCount counts the records of one resource of one account that the
// replica holds.
type ReplicaCount struct {
	AccountID, Resource string
	// Records are all records. Listed are those that a list of the resource
	// gave, and Pending those of them whose detail is not loaded.
	Records, Listed, Pending int64
}

// ReplicaCounts counts the records of every account and synced resource.
func (s *Store) ReplicaCounts(ctx context.Context) ([]ReplicaCount, error) {
	var queries []string
	var names []any
	for i, resource := range replica.SyncedResources() {
		queries = append(queries, fmt.Sprintf(`SELECT account_id::text,$%d::text,count(*),count(list_item),
 count(list_item) FILTER (WHERE detail_pending) FROM %s WHERE deleted_at IS NULL GROUP BY account_id`, i+1, resource.Table()))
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
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM `+resource.Table()+`
 WHERE account_id=$1 AND deleted_at IS NULL AND list_item IS NOT NULL AND synced_at>=$3 AND NOT (detail_pending AND $2)`,
		accountID, detailed, since).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count loaded replica records: %w", err)
	}
	return count, nil
}
