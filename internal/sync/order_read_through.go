package sync

import (
	"context"
	"net/url"
	"strconv"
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
			return recordPage(ctx, tx, account, revision, params, body)
		}
		return nil
	})
}

func recordPage(ctx context.Context, tx pgx.Tx, account string, revision int64, params url.Values, body []byte) error {
	limit, offset := int64(PageSize), int64(0)
	for name, dst := range map[string]*int64{"limit": &limit, "offset": &offset} {
		if raw := params[name]; len(raw) != 0 {
			value, err := strconv.ParseInt(raw[0], 10, 64)
			if len(raw) != 1 || err != nil {
				return nil
			}
			*dst = value
		}
	}
	if limit < 1 || limit > PageSize || offset < 0 {
		return nil
	}
	page, err := replica.DecodeOrderPage(body, limit, offset)
	if err != nil {
		return err
	}
	// Only an unfiltered, complete response can establish the default ordering.
	var scan int64
	if offset == 0 && page.Page.Total <= limit && len(params) == pagingParameters(params) {
		started, err := replica.StartOrderSweep(ctx, tx, account, revision, false)
		if err != nil {
			return err
		}
		if started {
			scan = revision
		}
	}
	if err := replica.StoreOrderPage(ctx, tx, account, page, revision, scan, false); err != nil {
		return err
	}
	if scan != 0 {
		return replica.CompleteOrderSweep(ctx, tx, account, scan, page.Page.Total, false)
	}
	return nil
}

func pagingParameters(params url.Values) int {
	count := 0
	for _, name := range []string{"limit", "offset"} {
		if params.Has(name) {
			count++
		}
	}
	return count
}
