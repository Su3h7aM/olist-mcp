package sync

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// detailKindSuffix marks a job kind that drains details after a list.
const detailKindSuffix = "-details"

// JobKind is the list job of a resource. It uses the existing table-based job
// key so durable jobs keep their checkpoints: the list keeps the old row.
func JobKind(resource replica.Resource) string {
	spec, ok := replica.ResourceByName(resource.Name)
	if !ok || spec.Resource != resource || spec.ListOperation == "" {
		return ""
	}
	return jobKind(spec)
}

// DetailJobKind is the detail job of a resource. It is a separate job from
// the list so that a long detail load never holds the next list start. The
// name extends the list kind.
func DetailJobKind(resource replica.Resource) string {
	spec, ok := replica.ResourceByName(resource.Name)
	if !ok || spec.Resource != resource || spec.ListOperation == "" {
		return ""
	}
	return jobKind(spec) + detailKindSuffix
}

func jobKind(spec replica.ResourceSpec) string { return "sync-" + spec.TableName() }

type Options struct {
	Now    func() time.Time
	Logger *slog.Logger
}

func Handlers(pool *pgxpool.Pool, fetch Fetch, opts Options) map[string]jobs.Handler {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	handlers := make(map[string]jobs.Handler)
	for _, spec := range replica.Registry() {
		if spec.ListOperation != "" {
			service := cycle{pool: pool, fetch: fetch, spec: spec, now: opts.Now, logger: opts.Logger}
			handlers[jobKind(spec)] = withSyncLease(service.runList)
			handlers[DetailJobKind(spec.Resource)] = withSyncLease(service.runDetail)
		}
	}
	return handlers
}

// withSyncLease gives each lease its own read state, so that the sync lane
// defers a read only before the first response of the lease.
func withSyncLease(handler jobs.Handler) jobs.Handler {
	return func(ctx context.Context, work *jobs.Work) error {
		return handler(proxy.WithSyncLease(ctx), work)
	}
}
