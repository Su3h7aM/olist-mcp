package sync

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

const (
	ReceivablesJob = "sync-receivables"
	PayablesJob    = "sync-payables"
)

type FinancialAccounts struct {
	cycle
	account replica.FinancialAccount
}

func NewReceivables(pool *pgxpool.Pool, fetch Fetch) *FinancialAccounts {
	return newFinancialAccounts(pool, fetch, replica.ReceivableAccount, "dataAtualizacao", replica.FormatReceivableUpdate)
}

func NewPayables(pool *pgxpool.Pool, fetch Fetch) *FinancialAccounts {
	service := newFinancialAccounts(pool, fetch, replica.PayableAccount, "", nil)
	service.oldestDetail = oldestPayableDetail
	return service
}

func newFinancialAccounts(pool *pgxpool.Pool, fetch Fetch, account replica.FinancialAccount, updateFilter string, formatUpdate func(time.Time) string) *FinancialAccounts {
	return &FinancialAccounts{account: account, cycle: cycle{pool: pool, fetch: fetch, resource: account.Resource,
		listOperation: account.ListOperation, updateFilter: updateFilter, updateParameter: formatUpdate,
		decodePage: account.DecodePage, storePage: account.StorePage}}
}

func (s *FinancialAccounts) Run(ctx context.Context, work *jobs.Work) error {
	return s.run(ctx, work, s.detail)
}

func (s *FinancialAccounts) detail(ctx context.Context, work *jobs.Work, state checkpoint, now time.Time) error {
	source := s.detailSource()
	if s.account.Resource == replica.Payables {
		source.done = s.refreshPayableDetails
	}
	return s.loadDetail(ctx, work, state, now, source)
}

func (s *FinancialAccounts) detailSource() detailSource {
	source := detailSource{
		operation:     s.account.DetailOperation,
		priority:      "(situacao IN ('aberto','parcial','atrasadas')) DESC NULLS LAST,data_emissao DESC NULLS LAST,olist_id DESC",
		missingFields: ",markers=NULL",
		load: func(ctx context.Context, account string, body []byte) ([]observation, error) {
			deps, err := s.account.Dependencies(body)
			if err != nil {
				return nil, err
			}
			return s.loadDependencies(ctx, account, deps)
		},
		store: s.account.StoreDetail,
		done:  s.finish,
	}
	if s.account.Resource == replica.Payables {
		source.missingFields = ",detail_checked_at=statement_timestamp(),markers=CASE WHEN markers_revision<$4 THEN NULL ELSE markers END"
	}
	return source
}
