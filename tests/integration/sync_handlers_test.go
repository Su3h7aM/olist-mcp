//go:build integration

package integration

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func syncTestHandlers(pool *pgxpool.Pool, fetch func(context.Context, string, olist.Request) (*olist.Response, error), clocks ...func() time.Time) map[string]jobs.Handler {
	var opts replicasync.Options
	if len(clocks) > 0 {
		opts.Now = clocks[0]
	}
	return replicasync.Handlers(pool, func(ctx context.Context, account string, request olist.Request) (*olist.Response, proxy.Report, error) {
		res, err := fetch(ctx, account, request)
		var report proxy.Report
		if !errors.Is(err, jobs.ErrDeferred) && !errors.Is(err, context.Canceled) {
			report.Attempts = 1
		}
		return res, report, err
	}, opts)
}
