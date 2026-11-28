package query

import (
	"context"
	"net/url"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// Mirror reads the replicated Olist routes after policy applies all filters.
type Mirror struct{ orders *Orders }

func NewMirror(pool *pgxpool.Pool) *Mirror { return &Mirror{orders: NewOrders(pool)} }

func (q *Mirror) Read(ctx context.Context, accountID, operation string, id int64, params url.Values) ([]byte, error) {
	pool := q.orders.pool
	switch operation {
	case replica.ListReceivables:
		statement, args, ok := receivableList(accountID, params)
		if !ok {
			return nil, nil
		}
		return read(ctx, pool, accountID, statement, args...)
	case replica.GetReceivable:
		return readDetail(ctx, pool, replica.Receivables, accountID, id, params, "detail", "NOT detail_pending")
	case replica.GetReceivableMarkers:
		return readDetail(ctx, pool, replica.Receivables, accountID, id, params, "markers", "true")
	default:
		return q.orders.Read(ctx, accountID, operation, id, params)
	}
}

func receivableList(account string, params url.Values) (string, []any, bool) {
	op, _ := catalog.ByID(replica.ListReceivables)
	args, recognized, valid := pageArgs(account, op, params)
	if !valid {
		return "", nil, false
	}
	filter := ""
	if values, present := params["situacao"]; present {
		parameter, ok := op.QueryParameter("situacao")
		// The contract lists atrasadas but gives no rule for selecting overdue records.
		if !ok || len(values) != 1 || values[0] == "atrasadas" || !parameter.Valid(values[0]) {
			return "", nil, false
		}
		filter = " AND p.situacao=$4"
		args = append(args, values[0])
		recognized++
	}
	if recognized != len(params) {
		return "", nil, false
	}
	return listStatement(replica.Receivables, filter), args, true
}
