// Package query builds account-scoped SQL for replica reads.
package query

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// Orders reads data for one authorized account UUID at a time. The mirror
// combines pages after applying each account's own grant.
type Orders struct{ pool *pgxpool.Pool }

func NewOrders(pool *pgxpool.Pool) *Orders { return &Orders{pool: pool} }

// Read returns nil when the replica cannot answer the whole request.
// params must include the fixed filters that policy applied.
func (q *Orders) Read(ctx context.Context, accountID, operation string, id int64, params url.Values) ([]byte, error) {
	switch operation {
	case replica.ListOrders:
		statement, args, ok := orderList(accountID, params)
		if !ok {
			return nil, nil
		}
		return read(ctx, q.pool, accountID, replica.Orders, statement, args...)
	case replica.GetOrder, replica.GetOrderMarkers:
		column, freshness := "detail", "NOT detail_pending"
		if operation == replica.GetOrderMarkers {
			column, freshness = "markers", "(NOT detail_pending OR markers_revision > list_revision)"
		}
		return readDetail(ctx, q.pool, replica.Orders, accountID, id, params, column, freshness)
	default:
		return nil, nil
	}
}

// Requests with an explicit order read through.
func orderList(account string, params url.Values) (string, []any, bool) {
	op, _ := catalog.ByID(replica.ListOrders)
	args, recognized, valid := pageArgs(account, op, params)
	if !valid {
		return "", nil, false
	}
	var filters strings.Builder
	for _, name := range []string{"numero", "situacao", "origemPedido", "idVendedor"} {
		values, present := params[name]
		if !present {
			continue
		}
		recognized++
		parameter, ok := op.QueryParameter(name)
		if !ok || len(values) != 1 || !parameter.Valid(values[0]) {
			return "", nil, false
		}
		predicate, value, valid := orderPredicate(name, values[0])
		if !valid {
			return "", nil, false
		}
		args = append(args, value)
		fmt.Fprintf(&filters, predicate, len(args))
	}

	// Any unknown parameter forces read-through, including if it is fixed by policy.
	if len(params) != recognized {
		return "", nil, false
	}
	return listStatement(replica.Orders, filters.String(), len(args)+1), args, true
}

func orderPredicate(name, value string) (string, int64, bool) {
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return "", 0, false
	}
	switch name {
	case "numero":
		return " AND NULLIF(p.list_item->>'numeroPedido','')::bigint=$%d::bigint", number, number > 0
	case "situacao":
		return " AND NULLIF(p.list_item->>'situacao','')::bigint=$%d::bigint", number, true
	case "origemPedido":
		return " AND NULLIF(p.list_item->>'origemPedido','')::bigint=$%d::bigint", number, true
	case "idVendedor":
		return " AND p.list_item->'vendedor'->'id'=to_jsonb($%d::bigint)", number, number > 0
	default:
		return "", 0, false
	}
}
