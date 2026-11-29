package sync

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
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

// Handlers returns the sync jobs that the worker schedules for each active account.
func Handlers(pool *pgxpool.Pool, fetch Fetch) map[string]jobs.Handler {
	return HandlersWithClock(pool, fetch, time.Now)
}

// HandlersWithClock sets the clock used to measure list coverage and schedule cycles.
func HandlersWithClock(pool *pgxpool.Pool, fetch Fetch, now func() time.Time) map[string]jobs.Handler {
	handlers := make(map[string]jobs.Handler)
	for _, spec := range replica.Registry() {
		if spec.ListOperation != "" {
			service := cycle{pool: pool, fetch: fetch, spec: spec, now: now}
			handlers[jobKind(spec)] = service.run
		}
	}
	return handlers
}
