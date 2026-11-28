package gateway

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/retry"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	ordersync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

const orderScheduleInterval = 30 * time.Second

type orderWorker struct {
	queue  *jobs.Queue
	runner *jobs.Runner
	store  *storage.Store
	logger *slog.Logger
}

func newOrderWorker(pool *pgxpool.Pool, store *storage.Store, logger *slog.Logger, fetch ordersync.Fetch) (*orderWorker, error) {
	// The worker keeps one lease connection while its HTTP calls, token lookup,
	// and observation reservation use another connection.
	if pool.Config().MaxConns < 2 {
		logger.Warn("order sync needs at least two database connections")
		return nil, nil
	}
	queue := jobs.NewQueue(pool)
	syncOrders := ordersync.NewOrders(pool, fetch)
	runner, err := jobs.NewRunner(queue, jobs.DefaultConfig(), map[string]jobs.Handler{ordersync.OrdersJob: syncOrders.Run})
	if err != nil {
		return nil, err
	}
	return &orderWorker{queue: queue, runner: runner, store: store, logger: logger}, nil
}

func (w *orderWorker) run(ctx context.Context) {
	if w == nil {
		return
	}
	var workers sync.WaitGroup
	workers.Go(func() {
		for ctx.Err() == nil {
			if err := w.runner.Run(ctx); err != nil && ctx.Err() == nil {
				w.logger.Warn("order sync worker stopped")
			}
			if !retry.Pause(ctx, time.Second) {
				return
			}
		}
	})
	ticker := time.NewTicker(orderScheduleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if err := w.schedule(ctx); err != nil && ctx.Err() == nil {
				w.logger.Warn("order sync schedule failed")
			}
		case <-ctx.Done():
			workers.Wait()
			return
		}
	}
}

func (w *orderWorker) schedule(ctx context.Context) error {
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
		id, err := w.queue.Enqueue(ctx, jobs.Request{Kind: ordersync.OrdersJob, AccountID: account.ID, IdempotencyKey: ordersync.OrdersJob})
		if err != nil {
			return err
		}
		if err := w.queue.RestartFailed(ctx, id, time.Now().Add(orderScheduleInterval)); err != nil {
			return err
		}
	}
	return nil
}
