package sync

import (
	"context"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// OrderReadThrough saves successful Olist responses on the caller path.
type OrderReadThrough struct{ pool *pgxpool.Pool }

func NewOrderReadThrough(pool *pgxpool.Pool) *OrderReadThrough { return &OrderReadThrough{pool: pool} }

func (r *OrderReadThrough) Reserve(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return replica.ReserveOrderRevision(ctx, r.pool)
}

func (r *OrderReadThrough) Record(ctx context.Context, account, operation string, id, revision int64, params url.Values, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		switch operation {
		case replica.GetOrder:
			if len(params) == 0 {
				return replica.StoreOrderDetail(ctx, tx, account, id, revision, body)
			}
		case replica.GetOrderMarkers:
			if len(params) == 0 {
				return replica.StoreMarkers(ctx, tx, account, id, revision, body)
			}
		case replica.ListOrders:
			return recordPage(ctx, tx, account, revision, params, body, replica.Orders, replica.DecodeOrderPage, replica.StoreOrderPage)
		}
		return nil
	})
}
