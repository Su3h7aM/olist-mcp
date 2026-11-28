package query

import (
	"context"
	"net/url"
	"strconv"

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
	case replica.ListContacts, replica.ListProducts:
		resource := replica.Contacts
		if operation == replica.ListProducts {
			resource = replica.Products
		}
		statement, args, ok := contactProductList(accountID, operation, resource, params)
		if !ok {
			return nil, nil
		}
		return read(ctx, pool, accountID, statement, args...)
	case replica.GetContact:
		return readDetail(ctx, pool, replica.Contacts, accountID, id, params, "detail", "NOT detail_pending")
	case replica.GetProduct:
		return readDetail(ctx, pool, replica.Products, accountID, id, params, "detail", "NOT detail_pending")
	case replica.GetReceivable:
		return readDetail(ctx, pool, replica.Receivables, accountID, id, params, "detail", "NOT detail_pending")
	case replica.GetReceivableMarkers:
		return readDetail(ctx, pool, replica.Receivables, accountID, id, params, "markers", "true")
	default:
		return q.orders.Read(ctx, accountID, operation, id, params)
	}
}

func contactProductList(account, operation string, resource replica.Resource, params url.Values) (string, []any, bool) {
	op, _ := catalog.ByID(operation)
	args, recognized, valid := pageArgs(account, op, params)
	if !valid {
		return "", nil, false
	}
	filter := ""
	for _, name := range []string{"situacao", "idVendedor"} {
		values, present := params[name]
		if !present {
			continue
		}
		parameter, ok := op.QueryParameter(name)
		if !ok || len(values) != 1 || !parameter.Valid(values[0]) {
			return "", nil, false
		}
		filter += " AND "
		arg := "$" + strconv.Itoa(len(args)+1)
		if name == "idVendedor" {
			id, err := strconv.ParseInt(values[0], 10, 64)
			if err != nil || id <= 0 {
				return "", nil, false
			}
			filter += "p.list_item#>'{vendedor,id}'=to_jsonb(" + arg + "::bigint)"
			args = append(args, id)
		} else {
			filter += "p.list_item->>'situacao'=" + arg
			args = append(args, values[0])
		}
		recognized++
	}
	if recognized != len(params) {
		return "", nil, false
	}
	return listStatement(resource, filter), args, true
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
