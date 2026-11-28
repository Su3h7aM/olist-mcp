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
		return read(ctx, q.pool, accountID, statement, args...)
	case replica.GetOrder, replica.GetOrderMarkers:
		if len(params) != 0 || id <= 0 {
			return nil, nil
		}
		column, freshness := "detail", "NOT detail_pending"
		if operation == replica.GetOrderMarkers {
			column, freshness = "markers", "(NOT detail_pending OR markers_revision > list_revision)"
		}
		return read(ctx, q.pool, accountID, `SELECT `+column+` FROM replica.pedido
  WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL AND missed_scans=0 AND `+freshness, accountID, id)
	default:
		return nil, nil
	}
}

// orderList uses the order observed in a complete upstream sweep. The
// specification does not identify a sort key for orderBy.
func orderList(account string, params url.Values) (string, []any, bool) {
	op, _ := catalog.ByID(replica.ListOrders)
	limit, offset := int64(100), int64(0)
	args := []any{account, nil, nil}
	var filters strings.Builder
	recognized := 0
	for _, name := range []string{"limit", "offset", "numero", "situacao", "origemPedido", "idVendedor"} {
		values, present := params[name]
		if !present {
			continue
		}
		recognized++
		parameter, ok := op.QueryParameter(name)
		if !ok || len(values) != 1 || !parameter.Valid(values[0]) {
			return "", nil, false
		}
		switch name {
		case "limit", "offset":
			value, err := strconv.ParseInt(values[0], 10, 64)
			if err != nil {
				return "", nil, false
			}
			if name == "limit" {
				limit = value
			} else {
				offset = value
			}
		default:
			predicate, value, valid := orderPredicate(name, values[0])
			if !valid {
				return "", nil, false
			}
			args = append(args, value)
			fmt.Fprintf(&filters, predicate, len(args))
		}
	}
	// Any unknown parameter forces read-through, including if it is fixed by policy.
	if len(params) != recognized || limit < 1 || limit > 100 || offset < 0 {
		return "", nil, false
	}
	args[1], args[2] = limit, offset
	return listStatement(replica.Orders, filters.String()), args, true
}

func orderPredicate(name, value string) (string, int64, bool) {
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return "", 0, false
	}
	switch name {
	case "numero":
		return " AND p.numero=$%d::bigint", number, number > 0
	case "situacao":
		return " AND p.situacao=$%d::bigint", number, true
	case "origemPedido":
		return " AND p.origem=$%d::bigint", number, true
	case "idVendedor":
		return " AND p.list_item->'vendedor'->'id'=to_jsonb($%d::bigint)", number, number > 0
	default:
		return "", 0, false
	}
}
