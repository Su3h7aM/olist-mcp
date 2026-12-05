package query

import (
	"context"
	"net/url"
	"strconv"
	"strings"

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
	case replica.ListReceivables, replica.GetReceivable, replica.GetReceivableMarkers:
		return q.readFinancialAccount(ctx, accountID, operation, id, params, replica.ReceivableAccount)
	case replica.ListPayables, replica.GetPayable, replica.GetPayableMarkers:
		return q.readFinancialAccount(ctx, accountID, operation, id, params, replica.PayableAccount)
	case replica.ListContacts, replica.ListProducts:
		resource := replica.Contacts
		if operation == replica.ListProducts {
			resource = replica.Products
		}
		statement, args, ok := contactProductList(accountID, operation, resource, params)
		if !ok {
			return nil, nil
		}
		return read(ctx, pool, accountID, resource, statement, args...)
	case replica.GetContact:
		return readDetail(ctx, pool, replica.Contacts, accountID, id, params, "detail", "NOT detail_pending")
	case replica.GetProduct:
		// A service has no product row, and its stored document does not have the
		// product shape, so a service ID reads through.
		return readDetail(ctx, pool, replica.Products, accountID, id, params, "detail", "NOT detail_pending")
	case replica.GetService:
		// The services list runs rarely. The detail window follows the products.
		services := replica.Services
		services.Cadence.List = replica.Products.Cadence.List
		return readDetail(ctx, pool, services, accountID, id, params, "detail", "NOT detail_pending")
	case replica.ListPaymentForms, replica.ListReceivingForms:
		op, _ := catalog.ByID(operation)
		args, recognized, valid := pageArgs(accountID, op, params)
		if !valid || recognized != len(params) {
			return nil, nil
		}
		spec, _ := replica.ResourceByName(replica.PaymentForms.Name)
		route := spec.ListRoute(operation)
		return readRoute(ctx, pool, accountID, replica.PaymentForms, route, routeListStatement(replica.PaymentForms, route, "", len(args)+1), args...)
	case replica.GetPaymentForm, replica.GetReceivingForm:
		return readDetail(ctx, pool, replica.PaymentForms, accountID, id, params, "detail", "NOT detail_pending")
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
	var conditions []string
	if params.Has("situacao") {
		conditions = append(conditions, `NOT EXISTS (SELECT FROM members WHERE list_item->>'situacao' IS NULL)`)
	}
	if operation == replica.ListProducts {
		conditions = append(conditions, replica.HasNoServices)
	}
	statement := listStatement(resource, filter, len(args)+1)
	if len(conditions) != 0 {
		statement += " WHERE " + strings.Join(conditions, " AND ")
	}
	return statement, args, true
}

func (q *Mirror) readFinancialAccount(ctx context.Context, accountID, operation string, id int64, params url.Values, resource replica.FinancialAccount) ([]byte, error) {
	pool := q.orders.pool
	switch operation {
	case resource.DetailOperation:
		return readDetail(ctx, pool, resource.Resource, accountID, id, params, "detail", "NOT detail_pending")
	case resource.MarkerOperation:
		return readDetail(ctx, pool, resource.Resource, accountID, id, params, "markers", "true")
	default:
		statement, args, ok := financialAccountList(accountID, params, resource)
		if !ok {
			return nil, nil
		}
		return read(ctx, pool, accountID, resource.Resource, statement, args...)
	}
}

func financialAccountList(account string, params url.Values, resource replica.FinancialAccount) (string, []any, bool) {
	op, _ := catalog.ByID(resource.ListOperation)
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
		filter = " AND p.list_item->>'situacao'=$4"
		args = append(args, values[0])
		recognized++
	}
	if values, present := params["idContato"]; present && resource.ListOperation == replica.ListPayables {
		if len(values) != 1 {
			return "", nil, false
		}
		id, err := strconv.ParseInt(values[0], 10, 64)
		if err != nil || id <= 0 {
			return "", nil, false
		}
		filter += " AND p.list_item#>'{cliente,id}'=to_jsonb($" + strconv.Itoa(len(args)+1) + "::bigint)"
		args = append(args, id)
		recognized++
	}
	if recognized != len(params) {
		return "", nil, false
	}
	return listStatement(resource.Resource, filter, len(args)+1), args, true
}
