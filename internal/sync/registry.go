package sync

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// JobKind uses the existing table-based job key so durable jobs keep their checkpoints.
func JobKind(resource replica.Resource) string {
	spec, ok := replica.ResourceByName(resource.Name)
	if !ok || spec.Resource != resource || spec.ListOperation == "" {
		return ""
	}
	return jobKind(spec)
}

func jobKind(spec replica.ResourceSpec) string { return "sync-" + spec.TableName() }

type fetchResponse func(context.Context, string, olist.Request) (*olist.Response, error)

func (fetch fetchResponse) withReport(ctx context.Context, account string, request olist.Request) (*olist.Response, proxy.Report, error) {
	res, err := fetch(ctx, account, request)
	return res, proxy.Report{}, err
}

// Handlers returns the sync jobs that the worker schedules for each active account.
func Handlers(pool *pgxpool.Pool, fetch fetchResponse) map[string]jobs.Handler {
	return handlers(pool, fetch.withReport, time.Now, nil)
}

// HandlersWithLogger reports complete cycles after the checkpoint commits.
func HandlersWithLogger(pool *pgxpool.Pool, fetch Fetch, logger *slog.Logger) map[string]jobs.Handler {
	return handlers(pool, fetch, time.Now, logger)
}

// HandlersWithClock sets the clock used to measure list coverage and schedule cycles.
func HandlersWithClock(pool *pgxpool.Pool, fetch fetchResponse, now func() time.Time) map[string]jobs.Handler {
	return handlers(pool, fetch.withReport, now, nil)
}

func handlers(pool *pgxpool.Pool, fetch Fetch, now func() time.Time, logger *slog.Logger) map[string]jobs.Handler {
	handlers := make(map[string]jobs.Handler)
	for _, spec := range replica.Registry() {
		if spec.ListOperation != "" {
			service := cycle{pool: pool, fetch: fetch, spec: spec, now: now, logger: logger}
			handlers[jobKind(spec)] = service.run
		}
	}
	return handlers
}
