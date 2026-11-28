package sync

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const ReceivablesJob = "sync-receivables"

type Receivables struct{ cycle }

func NewReceivables(pool *pgxpool.Pool, fetch Fetch) *Receivables {
	return &Receivables{cycle: cycle{pool: pool, fetch: fetch, resource: replica.Receivables,
		listOperation: replica.ListReceivables, updateFilter: "dataAtualizacao", updateParameter: replica.FormatReceivableUpdate,
		decodePage: replica.DecodeReceivablePage, storePage: replica.StoreReceivablePage}}
}

func (s *Receivables) Run(ctx context.Context, work *jobs.Work) error {
	return s.run(ctx, work, s.detail)
}

func (s *Receivables) detail(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	return s.loadDetail(ctx, work, state, now, detailSource{
		operation:     replica.GetReceivable,
		priority:      "(situacao IN ('aberto','parcial','atrasadas')) DESC NULLS LAST,data_emissao DESC NULLS LAST,olist_id DESC",
		missingFields: ",markers=NULL",
		load: func(ctx context.Context, account string, body []byte) ([]observation, error) {
			deps, err := replica.ReceivableDependencies(body)
			if err != nil {
				return nil, err
			}
			return s.loadDependencies(ctx, account, deps)
		},
		store: replica.StoreReceivableDetail,
		done:  s.finish,
	})
}
