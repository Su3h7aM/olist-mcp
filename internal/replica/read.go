// Package replica holds the common rules for replicated data.
package replica

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// BeginRead opens a read-only transaction for the account IDs granted by policy.
// The caller must commit or roll back the returned transaction and use only
// SQL built by the Gateway.
func BeginRead(ctx context.Context, pool *pgxpool.Pool, accountIDs []string) (pgx.Tx, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, fmt.Errorf("begin replica read: %w", err)
	}
	if _, err = tx.Exec(ctx, "SET LOCAL ROLE gateway_replica_reader"); err == nil {
		if accountIDs == nil {
			accountIDs = []string{}
		}
		_, err = tx.Exec(ctx, "SELECT set_config('gateway.account_ids', ($1::text[]::uuid[])::text, true)", accountIDs)
	}
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
		return nil, fmt.Errorf("set replica read scope: %w", err)
	}
	return tx, nil
}
