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
func RequestList(ctx context.Context, pool *pgxpool.Pool, account string, resource replica.Resource, now func() time.Time) (time.Duration, error) {
	kind := JobKind(resource)
	if kind == "" {
		return defaultListEstimate, nil
	}
	if err := jobs.NewQueue(pool).RequestRun(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind}); err != nil {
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
