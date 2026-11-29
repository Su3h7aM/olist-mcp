package sync

import (
	"context"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// ReadThrough saves successful Olist responses on the caller path.
type ReadThrough struct{ pool *pgxpool.Pool }

func NewReadThrough(pool *pgxpool.Pool) *ReadThrough { return &ReadThrough{pool: pool} }

func (r *ReadThrough) Reserve(ctx context.Context) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return replica.ReserveRevision(ctx, r.pool)
}

func (r *ReadThrough) Record(ctx context.Context, account, operation string, id, revision int64, params url.Values, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		switch operation {
		case replica.GetContact:
			if len(params) == 0 {
				return replica.Contacts.StoreReferenceDetail(ctx, tx, account, id, revision, body)
			}
		case replica.GetProduct:
			if len(params) == 0 {
				return replica.Products.StoreReferenceDetail(ctx, tx, account, id, revision, body)
			}
		case replica.ListContacts, replica.ListProducts:
			if operation == replica.ListProducts {
				if params.Has("idListaPreco") {
					return recordPage(ctx, tx, account, revision, params, body, replica.Products, replica.DecodeContactProductPage, replica.StorePriceListReferences)
				}
				return recordPage(ctx, tx, account, revision, params, body, replica.Products, replica.DecodeContactProductPage, replica.Products.StoreReferencePage)
			}
			return recordPage(ctx, tx, account, revision, params, body, replica.Contacts, replica.DecodeContactProductPage, replica.Contacts.StoreReferencePage)
		case replica.GetOrder:
			if len(params) == 0 {
				return replica.StoreOrderDetail(ctx, tx, account, id, revision, body)
			}
		case replica.GetOrderMarkers:
			if len(params) == 0 {
				return replica.StoreMarkers(ctx, tx, account, id, revision, body)
			}
		case replica.GetReceivable, replica.GetReceivableMarkers, replica.ListReceivables:
			return recordFinancialAccount(ctx, tx, account, operation, id, revision, params, body, replica.ReceivableAccount)
		case replica.GetPayable, replica.GetPayableMarkers, replica.ListPayables:
			if operation == replica.ListPayables && len(params) != pagingParameters(params) {
				return nil
			}
			return recordFinancialAccount(ctx, tx, account, operation, id, revision, params, body, replica.PayableAccount)
		case replica.ListOrders:
			return recordPage(ctx, tx, account, revision, params, body, replica.Orders, replica.DecodeOrderPage, replica.StoreOrderPage)
		}
		return nil
	})
}

func recordFinancialAccount(ctx context.Context, tx pgx.Tx, account, operation string, id, revision int64, params url.Values, body []byte, resource replica.FinancialAccount) error {
	if operation == resource.ListOperation {
		return recordPage(ctx, tx, account, revision, params, body, resource.Resource, resource.DecodePage, resource.StorePage)
	}
	if len(params) != 0 {
		return nil
	}
	if operation == resource.DetailOperation {
		return resource.StoreDetail(ctx, tx, account, id, revision, body)
	}
	return resource.StoreMarkers(ctx, tx, account, id, revision, body)
}
