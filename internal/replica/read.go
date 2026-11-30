// Package replica holds the common rules for replicated data.
package replica

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// BeginRead opens a read-only transaction for the account IDs granted by policy.
// The caller must commit or roll back the returned transaction and use only
// SQL built by the Gateway.
func BeginRead(ctx context.Context, pool *pgxpool.Pool, accountIDs []string) (pgx.Tx, error) {
	return beginRead(ctx, pool, accountIDs, "")
}

// BeginSnapshotRead keeps replica rows and coverage in the same snapshot.
func BeginSnapshotRead(ctx context.Context, pool *pgxpool.Pool, accountIDs []string) (pgx.Tx, error) {
	return beginRead(ctx, pool, accountIDs, pgx.RepeatableRead)
}

func beginRead(ctx context.Context, pool *pgxpool.Pool, accountIDs []string, isolation pgx.TxIsoLevel) (pgx.Tx, error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: isolation, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, telemetry.WrapCause("begin replica read", err)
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
		return nil, telemetry.WrapCause("set replica read scope", err)
	}
	return tx, nil
}
