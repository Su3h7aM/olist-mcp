//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// newSyncQueue starts a job runner with the handlers of a test and returns its
// queue.
func newSyncQueue(t *testing.T, pool *pgxpool.Pool, handlers map[string]jobs.Handler) *jobs.Queue {
	t.Helper()
	queue := jobs.NewQueue(pool)
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	return queue
}

// runResourceSync enqueues one sync cycle of a resource for an account and
// returns the time its coverage row moved past the given start.
func runResourceSync(t *testing.T, ctx context.Context, pool *pgxpool.Pool, queue *jobs.Queue, account string, resource replica.Resource, after time.Time) time.Time {
	t.Helper()
	kind := replicasync.JobKind(resource)
	id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind})
	if err != nil {
		t.Fatal(err)
	}
	if !after.IsZero() {
		if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE id=$1`, id); err != nil {
			t.Fatal(err)
		}
	}
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for deadline.Err() == nil {
		var latest time.Time
		err = pool.QueryRow(deadline, `SELECT list_observed_at FROM replica_coverage WHERE account_id=$1 AND resource=$2
    AND initial_load_done AND list_observed_at > $3`, account, resource.Name, after).Scan(&latest)
		if err == nil {
			waitDetailDrained(t, ctx, pool, account, resource)
			return latest
		}
		time.Sleep(10 * time.Millisecond)
	}
	var state string
	var checkpoint []byte
	var failure string
	_ = pool.QueryRow(ctx, "SELECT state,checkpoint,last_error FROM jobs WHERE id=$1", id).Scan(&state, &checkpoint, &failure)
	t.Fatalf("%s sync did not finish: state %s, checkpoint %s, error %s", kind, state, checkpoint, failure)
	return time.Time{}
}
