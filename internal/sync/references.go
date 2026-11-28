package sync

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const (
	ContactsJob = "sync-contacts"
	ProductsJob = "sync-products"
)

// References synchronizes the standalone contact or product resource.
type References struct {
	cycle
	source detailSource
}

func NewContacts(pool *pgxpool.Pool, fetch Fetch) *References {
	return newReferences(pool, fetch, replica.Contacts, replica.ListContacts, replica.GetContact, "dataAtualizacao",
		"(list_item->>'situacao' IN ('A','B'))")
}

func NewProducts(pool *pgxpool.Pool, fetch Fetch) *References {
	return newReferences(pool, fetch, replica.Products, replica.ListProducts, replica.GetProduct, "dataAlteracao",
		"(list_item->>'situacao' = 'A')")
}

func newReferences(pool *pgxpool.Pool, fetch Fetch, resource replica.Resource, list, detail, update, active string) *References {
	s := &References{cycle: cycle{pool: pool, fetch: fetch, resource: resource, listOperation: list,
		updateFilter: update, updateParameter: func(t time.Time) string { return t.Format(time.DateTime) },
		decodePage: replica.DecodeContactProductPage, storePage: resource.StoreReferencePage}}
	s.source = detailSource{
		operation: detail, priority: active + " DESC NULLS LAST,list_revision DESC NULLS LAST,olist_id DESC",
		missingFields: ",detail_loaded=false", store: resource.StoreReferenceDetail, done: s.finish,
	}
	return s
}

func (s *References) Run(ctx context.Context, work *jobs.Work) error {
	return s.run(ctx, work, func(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
		return s.loadDetail(ctx, work, state, now, s.source)
	})
}
