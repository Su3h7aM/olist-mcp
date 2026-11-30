package gateway

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/retry"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const replicaScheduleInterval = 30 * time.Second

type replicaWorker struct {
	queue  *jobs.Queue
	runner *jobs.Runner
	store  *storage.Store
	logger *slog.Logger
	kinds  []string
}

func newReplicaWorker(pool *pgxpool.Pool, store *storage.Store, logger *slog.Logger, fetch replicasync.Fetch) (*replicaWorker, error) {
	// The worker keeps one lease connection while its HTTP calls, token lookup,
	// and observation reservation use another connection.
	if pool.Config().MaxConns < 2 {
		logger.Warn("replica sync needs at least two database connections")
		return nil, nil
	}
	queue := jobs.NewQueue(pool)
	handlers := replicasync.HandlersWithLogger(pool, fetch, logger)
	config := jobs.DefaultConfig()
	config.OnFailure = func(job jobs.Job, err error) {
		// One line for each attempt that failed. Describe keeps the text of the
		// error out, so this line holds no response body, value or token.
		attrs := []slog.Attr{slog.String("kind", job.Kind), slog.String("account_id", job.AccountID),
			slog.String("resource", strings.TrimPrefix(job.Kind, "sync-")), slog.Int("attempt", job.Attempts+1)}
		logger.LogAttrs(context.Background(), slog.LevelError, "replica sync job failed", append(attrs, replicasync.JobFailureFields(err)...)...)
	}
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		return nil, err
	}
	return &replicaWorker{queue: queue, runner: runner, store: store, logger: logger, kinds: slices.Sorted(maps.Keys(handlers))}, nil
}

func (w *replicaWorker) run(ctx context.Context) {
	if w == nil {
		return
	}
	var workers sync.WaitGroup
	workers.Go(func() {
		for ctx.Err() == nil {
			if err := w.runner.Run(ctx); err != nil && ctx.Err() == nil {
				w.logger.LogAttrs(ctx, slog.LevelWarn, "replica sync worker stopped", telemetry.FailureFields(err)...)
			}
			if !retry.Pause(ctx, time.Second) {
				return
			}
		}
	})
	ticker := time.NewTicker(replicaScheduleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := w.schedule(ctx); err != nil && ctx.Err() == nil {
				w.logger.LogAttrs(ctx, slog.LevelWarn, "replica sync schedule failed", telemetry.FailureFields(err)...)
			}
		case <-ctx.Done():
			workers.Wait()
			return
		}
	}
}

func (w *replicaWorker) schedule(ctx context.Context) error {
	registered, err := w.store.List(ctx)
	if err != nil {
		return err
	}
	for _, account := range registered {
		// Account status is the source of truth for queue authorization pauses.
		if account.Status != accounts.StatusActive {
			continue
		}
		if err := w.queue.SetPaused(ctx, account.ID, false); err != nil {
			return err
		}
		for _, kind := range w.kinds {
			id, err := w.queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account.ID, IdempotencyKey: kind})
			if err != nil {
				return err
			}
			if err := w.queue.RestartFailed(ctx, id, time.Now().Add(replicaScheduleInterval)); err != nil {
				return err
			}
		}
	}
	return nil
}
