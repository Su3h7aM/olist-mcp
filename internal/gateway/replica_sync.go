package gateway

import (
	"context"
	"errors"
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

const (
	replicaScheduleInterval = 30 * time.Second
	// replicaSyncWorkers bounds the sync leases that run at once. The queue
	// runs one lease for each account, so this is also the number of accounts
	// that can sync at the same time.
	replicaSyncWorkers = 8
)

// syncWorkers returns the number of workers that a database pool can serve.
// Each worker keeps one lease connection while its HTTP calls, token lookup,
// and observation reservation use another connection.
func syncWorkers(maxConns int32) int {
	return min(replicaSyncWorkers, int(maxConns/2))
}

type replicaWorker struct {
	queue   *jobs.Queue
	runner  *jobs.Runner
	workers int
	store   *storage.Store
	logger  *slog.Logger
	kinds   []string
}

func newReplicaWorker(pool *pgxpool.Pool, store *storage.Store, logger *slog.Logger, fetch replicasync.Fetch) (*replicaWorker, error) {
	workers := syncWorkers(pool.Config().MaxConns)
	if workers == 0 {
		logger.Warn("replica sync needs at least two database connections")
		return nil, nil
	}
	queue := jobs.NewQueue(pool)
	handlers := replicasync.Handlers(pool, fetch, replicasync.Options{Logger: logger})
	config := jobs.DefaultConfig()
	config.OnFailure = func(job jobs.Job, err error) {
		if errors.Is(err, jobs.ErrResourceUnavailable) {
			return
		}
		// One line for each attempt that failed. Describe keeps the text of the
		// error out, so this line holds no response body, value or token.
		attrs := []slog.Attr{slog.String("kind", job.Kind), slog.String("account_id", job.AccountID),
			slog.String("resource", strings.TrimPrefix(job.Kind, "sync-")), slog.Int("attempt", job.Attempts+1)}
		logger.LogAttrs(context.Background(), slog.LevelError, "replica sync job failed", append(attrs, replicasync.JobFailureFields(err)...)...)
	}
	config.OnDeferred = logDeferral(logger)
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		return nil, err
	}
	return &replicaWorker{queue: queue, runner: runner, workers: workers, store: store, logger: logger, kinds: slices.Sorted(maps.Keys(handlers))}, nil
}

// logDeferral writes the line of a released job. A deferral is not a failure,
// so the line has no failure counters.
func logDeferral(logger *slog.Logger) func(jobs.Job, *jobs.Deferral) {
	return func(job jobs.Job, deferral *jobs.Deferral) {
		logger.LogAttrs(context.Background(), slog.LevelDebug, "replica sync job deferred",
			slog.String("account_id", job.AccountID), slog.String("kind", job.Kind), slog.String("reason", deferral.Reason()))
	}
}

func (w *replicaWorker) run(ctx context.Context) {
	if w == nil {
		return
	}
	var workers sync.WaitGroup
	for range w.workers {
		workers.Go(func() { w.work(ctx) })
	}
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

// work runs one worker until ctx ends, and starts it again after an error.
func (w *replicaWorker) work(ctx context.Context) {
	for ctx.Err() == nil {
		if err := w.runner.Run(ctx); err != nil && ctx.Err() == nil {
			w.logger.LogAttrs(ctx, slog.LevelWarn, "replica sync worker stopped", telemetry.FailureFields(err)...)
		}
		if !retry.Pause(ctx, time.Second) {
			return
		}
	}
}

func (w *replicaWorker) schedule(ctx context.Context) error {
	registered, err := w.store.List(ctx)
	if err != nil {
		return err
	}
	// Account status is the source of truth for queue authorization pauses.
	var active []string
	for _, account := range registered {
		if account.Status == accounts.StatusActive {
			active = append(active, account.ID)
		}
	}
	replicasync.ScheduleAccounts(ctx, w.queue, active, w.kinds, time.Now().Add(replicaScheduleInterval), func(accountID string, err error) {
		if ctx.Err() == nil {
			w.logger.LogAttrs(ctx, slog.LevelWarn, "replica sync schedule failed",
				append(telemetry.FailureFields(err), slog.String("account_id", accountID))...)
		}
	})
	return nil
}
