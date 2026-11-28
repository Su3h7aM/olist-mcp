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

// demoCoverage is the sync state of one resource of one account.
type demoCoverage struct {
	// age is the time since the last complete sync; zero when the initial load
	// did not finish.
	age    time.Duration
	failed bool
	// reauthorize records that Olist asked for a new authorization.
	reauthorize bool
}

// everyResource is the same state for each synced resource.
func everyResource(state demoCoverage) map[replica.Resource]demoCoverage {
	states := map[replica.Resource]demoCoverage{}
	for _, resource := range replica.SyncedResources() {
		states[resource] = state
	}
	return states
}

// seedSync records each state of the sync page. north, north_annex and west
// keep no coverage, and neither do some resources of valley: their sync never
// started.
func seedSync(ctx context.Context, pool *pgxpool.Pool, ids map[string]string) error {
	queue := jobs.NewQueue(pool)
	// The demo Gateway runs the real sync worker. A job that is not due for a
	// year keeps it from replacing the states below.
	kinds := []string{ordersync.OrdersJob, ordersync.ReceivablesJob, ordersync.PayablesJob, ordersync.ContactsJob, ordersync.ProductsJob}
	for _, id := range ids {
		for _, kind := range kinds {
			if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: id, IdempotencyKey: kind, NextRun: time.Now().AddDate(1, 0, 0)}); err != nil {
				return err
			}
		}
	}
	for slug, states := range map[string]map[replica.Resource]demoCoverage{
		currentAccount: everyResource(demoCoverage{age: 3 * time.Minute}),
		"east": {
			replica.Orders:      {age: 5 * time.Hour, failed: true},
			replica.Receivables: {age: 7 * time.Minute},
			replica.Contacts:    {age: 3 * time.Hour, failed: true},
			replica.Products:    {age: 9 * time.Minute},
			replica.Payables:    {},
		},
		"valley": {
			replica.Orders:      {},
			replica.Receivables: {failed: true},
			replica.Contacts:    {age: 12 * time.Minute},
		},
		"riverside": everyResource(demoCoverage{age: 26 * time.Hour, reauthorize: true}),
		"south":     everyResource(demoCoverage{age: 9 * 24 * time.Hour}),
	} {
		for resource, state := range states {
			var lastSync *time.Time
			var lag *time.Duration
			if state.age > 0 {
				at, took := time.Now().Add(-state.age), 40*time.Second
				lastSync, lag = &at, &took
			}
			lastError := ""
			switch {
			case state.reauthorize:
				lastError = replica.CoverageAuthorizationRequired
			case state.failed:
				lastError = resource.SyncFailure()
			}
			if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,initial_load_done,last_sync,lag,last_error)
 VALUES ($1,$2,$3,$4,$5,NULLIF($6,''))`, ids[slug], resource.Name, lastSync != nil, lastSync, lag, lastError); err != nil {
				return err
			}
		}
	}
	return queue.SetPaused(ctx, ids["riverside"], true)
}

// keepCurrent completes the demo syncs of one account from time to time until
// ctx ends, so that it stays current while the demo runs.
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
