package main

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	ordersync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// currentAccount is the account whose demo sync stays healthy.
const currentAccount = "central"

// seedSync records each state of the sync page. north and west keep no
// coverage: their sync never started.
func seedSync(ctx context.Context, pool *pgxpool.Pool, ids map[string]string) error {
	queue := jobs.NewQueue(pool)
	// The demo Gateway runs the real sync worker. A job that is not due for a
	// year keeps it from replacing the states below.
	for _, id := range ids {
		if _, err := queue.Enqueue(ctx, jobs.Request{Kind: ordersync.OrdersJob, AccountID: id, IdempotencyKey: ordersync.OrdersJob, NextRun: time.Now().AddDate(1, 0, 0)}); err != nil {
			return err
		}
	}
	for _, example := range []struct {
		slug string
		// age is the time since the last complete sync; zero when the initial
		// load did not finish.
		age       time.Duration
		lastError string
	}{
		{currentAccount, 3 * time.Minute, ""},
		{"east", 5 * time.Hour, replica.CoverageSyncFailed},
		{"valley", 0, ""},
		{"riverside", 26 * time.Hour, replica.CoverageAuthorizationRequired},
		{"south", 9 * 24 * time.Hour, ""},
	} {
		var lastSync *time.Time
		var lag *time.Duration
		if example.age > 0 {
			at, took := time.Now().Add(-example.age), 40*time.Second
			lastSync, lag = &at, &took
		}
		if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,initial_load_done,last_sync,lag,last_error)
 VALUES ($1,$2,$3,$4,$5,NULLIF($6,''))`, ids[example.slug], replica.Orders.Name, lastSync != nil, lastSync, lag, example.lastError); err != nil {
			return err
		}
	}
	return queue.SetPaused(ctx, ids["riverside"], true)
}

// keepCurrent completes a demo sync from time to time until ctx ends, so that
// one account stays current while the demo runs.
func keepCurrent(ctx context.Context, pool *pgxpool.Pool) {
	ticker := time.NewTicker(replica.Orders.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			// A failure only lets the account fall behind.
			_, _ = pool.Exec(ctx, `UPDATE replica_coverage c SET last_sync=statement_timestamp() FROM accounts a
 WHERE a.id=c.account_id AND a.slug=$1`, currentAccount)
		}
	}
}
