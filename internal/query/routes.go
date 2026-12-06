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

// Mirror reads the replicated Olist routes after policy applies all filters. It
// returns nil when the replica cannot answer the whole request, so the caller
// reads through.
type Mirror struct{ pool *pgxpool.Pool }

// Orders is the mirror, which tests use for the order routes.
type Orders = Mirror

func NewMirror(pool *pgxpool.Pool) *Mirror { return &Mirror{pool: pool} }
func NewOrders(pool *pgxpool.Pool) *Orders { return NewMirror(pool) }

// filter selects the records that a list filter names. predicate takes the
// argument index in %d. Any parameter that no filter names forces read-through,
// also one that policy fixed.
type filter struct {
	param, predicate string
	// number parses the value: positive IDs, any integer, or text when zero.
	number int
	// reject names a value that the contract lists and the replica cannot select.
	reject string
	// guard holds when the filter applies: no listed record may lack the field.
	guard string
}

const (
	positive = iota + 1
	integer
)

type route struct {
	resource replica.Resource
	// list routes read the published list; detail and marker routes read one record.
	list, markers bool
	filters       []filter
	// where limits the whole list, and fresh limits a marker read.
	where, fresh string
}

const (
	listedStatus = "p.list_item->>'situacao'=$%d"
	sellerFilter = "p.list_item#>'{vendedor,id}'=to_jsonb($%d::bigint)"
	noneMissing  = `NOT EXISTS (SELECT FROM members WHERE list_item->>'situacao' IS NULL)`
	orderMarkers = "(NOT detail_pending OR markers_revision > list_revision)"
	orderInteger = "NULLIF(p.list_item->>'%s','')::bigint=$%%d::bigint"
)

var contactStatus = filter{param: "situacao", predicate: listedStatus, guard: noneMissing}

var routes = func() map[string]route {
	// The services list runs rarely. The detail window follows the products.
	services := replica.Services
	services.Cadence.List = replica.Products.Cadence.List
	listed := func(resource replica.Resource, where string, filters ...filter) route {
		return route{resource: resource, list: true, filters: filters, where: where}
	}
	detail := func(resource replica.Resource) route { return route{resource: resource} }
	marker := func(resource replica.Resource, fresh string) route {
		return route{resource: resource, markers: true, fresh: fresh}
	}
	// The contract lists atrasadas but gives no rule for selecting overdue records.
	bill := filter{param: "situacao", predicate: listedStatus, reject: "atrasadas"}
	return map[string]route{
		replica.ListOrders: listed(replica.Orders, "",
			filter{param: "numero", predicate: fmt.Sprintf(orderInteger, "numeroPedido"), number: positive},
			filter{param: "situacao", predicate: fmt.Sprintf(orderInteger, "situacao"), number: integer},
			filter{param: "origemPedido", predicate: fmt.Sprintf(orderInteger, "origemPedido"), number: integer},
			filter{param: "idVendedor", predicate: "p.list_item->'vendedor'->'id'=to_jsonb($%d::bigint)", number: positive}),
		replica.ListContacts:    listed(replica.Contacts, "", contactStatus, filter{param: "idVendedor", predicate: sellerFilter, number: positive}),
		replica.ListProducts:    listed(replica.Products, replica.HasNoServices, contactStatus, filter{param: "idVendedor", predicate: sellerFilter, number: positive}),
		replica.ListReceivables: listed(replica.Receivables, "", bill),
		replica.ListPayables: listed(replica.Payables, "", bill,
			filter{param: "idContato", predicate: "p.list_item#>'{cliente,id}'=to_jsonb($%d::bigint)", number: positive}),
		replica.ListPaymentForms:   listed(replica.PaymentForms, ""),
		replica.ListReceivingForms: listed(replica.PaymentForms, ""),
		replica.GetOrder:           detail(replica.Orders),
		replica.GetContact:         detail(replica.Contacts),
		// A service has no product row, and its stored document does not have the
		// product shape, so a service ID reads through.
		replica.GetProduct:           detail(replica.Products),
		replica.GetService:           detail(services),
		replica.GetPaymentForm:       detail(replica.PaymentForms),
		replica.GetReceivingForm:     detail(replica.PaymentForms),
		replica.GetReceivable:        detail(replica.Receivables),
		replica.GetPayable:           detail(replica.Payables),
		replica.GetOrderMarkers:      marker(replica.Orders, orderMarkers),
		replica.GetReceivableMarkers: marker(replica.Receivables, "true"),
		replica.GetPayableMarkers:    marker(replica.Payables, "true"),
	}
}()

func (q *Mirror) Read(ctx context.Context, accountID, operation string, id int64, params url.Values) ([]byte, error) {
	r, ok := routes[operation]
	switch {
	case !ok:
		return nil, nil
	case r.markers:
		return readMarkers(ctx, q.pool, r.resource, accountID, id, params, r.fresh)
	case !r.list:
		return readDetail(ctx, q.pool, r.resource, accountID, id, params, "detail", "NOT detail_pending")
	}
	statement, args, ok := r.statement(accountID, operation, params)
	if !ok {
		return nil, nil
	}
	spec, _ := replica.ResourceByName(r.resource.Name)
	return readRoute(ctx, q.pool, accountID, r.resource, spec.ListRoute(operation), statement, args...)
}

func (r route) statement(account, operation string, params url.Values) (string, []any, bool) {
	op, _ := catalog.ByID(operation)
	args, recognized, valid := pageArgs(account, op, params)
	if !valid {
		return "", nil, false
	}
	var filters strings.Builder
	var conditions []string
	if r.where != "" {
		conditions = append(conditions, r.where)
	}
	for _, f := range r.filters {
		values, present := params[f.param]
		if !present {
			continue
		}
		parameter, ok := op.QueryParameter(f.param)
		if !ok || len(values) != 1 || values[0] == f.reject || !parameter.Valid(values[0]) {
			return "", nil, false
		}
		var arg any = values[0]
		if f.number != 0 {
			number, err := strconv.ParseInt(values[0], 10, 64)
			if err != nil || f.number == positive && number <= 0 {
				return "", nil, false
			}
			arg = number
		}
		args = append(args, arg)
		fmt.Fprintf(&filters, " AND "+f.predicate, len(args))
		if f.guard != "" {
			conditions = append(conditions, f.guard)
		}
		recognized++
	}
	if recognized != len(params) {
		return "", nil, false
	}
	spec, _ := replica.ResourceByName(r.resource.Name)
	statement := routeListStatement(r.resource, spec.ListRoute(operation), filters.String(), len(args)+1)
	if len(conditions) != 0 {
		statement += " WHERE " + strings.Join(conditions, " AND ")
	}
	return statement, args, true
}
