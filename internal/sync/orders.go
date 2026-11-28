package sync

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const OrdersJob = "sync-orders"

// Orders synchronizes the order list and the resources referenced by details.
type Orders struct{ cycle }

func NewOrders(pool *pgxpool.Pool, fetch Fetch) *Orders {
	return &Orders{cycle: cycle{pool: pool, fetch: fetch, resource: replica.Orders, listOperation: replica.ListOrders,
		updateParameter: func(t time.Time) string { return t.Format(time.DateOnly) },
		decodePage:      replica.DecodeOrderPage, storePage: replica.StoreOrderPage}}
}

func (s *Orders) Run(ctx context.Context, work *jobs.Work) error {
	return s.run(ctx, work, s.detail, s.refreshReferences)
}

func (s *Orders) detail(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	return s.loadDetail(ctx, work, state, now, detailSource{
		operation:     replica.GetOrder,
		priority:      "(situacao IN (0,3,4,7)) DESC NULLS LAST,data_criacao DESC NULLS LAST,olist_id DESC",
		missingFields: ",markers=NULL",
		missingGuard:  " AND write_revision <= $4",
		load: func(ctx context.Context, account string, body []byte) ([]observation, error) {
			deps, err := replica.OrderDependencies(body)
			if err != nil {
				return nil, err
			}
			return s.loadDependencies(ctx, account, deps)
		},
		store: replica.StoreOrderDetail,
		done: func(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
			if state.Watermark.IsZero() {
				return s.finish(ctx, work, state, now)
			}
			state.Stage, state.Offset = "reference", 0
			return save(work, state, now, nil)
		},
	})
}
