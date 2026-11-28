package storage

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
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
