package admin

import (
	"context"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Page sizes of the activity lists.
const (
	RequestPageSize = 50
	AuditPageSize   = 50
)

// ActivityStore reads what credentials and operators did.
type ActivityStore interface {
	ListAccessLogs(context.Context, storage.AccessLogFilter) ([]storage.AccessLogEntry, error)
	AccessLog(context.Context, int64) (storage.AccessLogEntry, error)
	OlistDenials(context.Context, string) (map[string]time.Time, error)
	LatestAccessLogID(context.Context) (int64, error)
	UsageByCredential(context.Context, time.Time) ([]storage.Usage, error)
	UsageByAccount(context.Context, time.Time) ([]storage.Usage, error)
	AccountSummaries(context.Context) ([]storage.AccountSummary, error)
	ListAudit(context.Context, storage.AuditFilter) ([]storage.AuditEntry, error)
}

// Activity implements the monitoring use cases: the access log (D0046), usage
// and the audit trail (D0045). It changes nothing.
type Activity struct {
	store   ActivityStore
	budgets *ratelimit.Registry
}

// NewActivity creates an activity service backed by store.
func NewActivity(store ActivityStore, budgets *ratelimit.Registry) *Activity {
	return &Activity{store: store, budgets: budgets}
}

// Requests returns one page of the access log, newest first, and whether older
// requests match too.
func (a *Activity) Requests(ctx context.Context, filter storage.AccessLogFilter) ([]storage.AccessLogEntry, bool, error) {
	filter.Limit = RequestPageSize + 1
	entries, err := a.store.ListAccessLogs(ctx, filter)
	return page(entries, RequestPageSize, err)
}

// Request returns one request of the access log. The error is
// storage.ErrNotFound when there is none.
func (a *Activity) Request(ctx context.Context, id int64) (storage.AccessLogEntry, error) {
	return a.store.AccessLog(ctx, id)
}

// OlistDenials returns the last recorded Olist denial for each operation of an account.
func (a *Activity) OlistDenials(ctx context.Context, account string) (map[string]time.Time, error) {
	return a.store.OlistDenials(ctx, account)
}

// Usage is the summary of the requests of a period.
type Usage struct {
	Credentials, Accounts []storage.Usage
	Budgets               []AccountBudgetUsage
}

type AccountBudgetUsage struct {
	storage.AccountSummary
	ratelimit.BudgetUsage
}

// Usage summarizes the requests since a time per credential and per account.
func (a *Activity) Usage(ctx context.Context, since time.Time) (Usage, error) {
	credentials, err := a.store.UsageByCredential(ctx, since)
	if err != nil {
		return Usage{}, err
	}
	byAccount, err := a.store.UsageByAccount(ctx, since)
	if err != nil {
		return Usage{}, err
	}
	list, err := a.store.AccountSummaries(ctx)
	if err != nil {
		return Usage{}, err
	}
	budgets := make([]AccountBudgetUsage, 0, len(list))
	for _, account := range list {
		budgets = append(budgets, a.AccountBudget(account))
	}
	return Usage{Credentials: credentials, Accounts: byAccount, Budgets: budgets}, nil
}

func (a *Activity) AccountBudget(account storage.AccountSummary) AccountBudgetUsage {
	return AccountBudgetUsage{AccountSummary: account, BudgetUsage: a.budgets.Usage(account.ID)}
}

// Audit returns one page of matching administrative actions, newest first,
// and whether older actions match too.
func (a *Activity) Audit(ctx context.Context, filter storage.AuditFilter) ([]storage.AuditEntry, bool, error) {
	filter.Limit = AuditPageSize + 1
	entries, err := a.store.ListAudit(ctx, filter)
	return page(entries, AuditPageSize, err)
}

// page cuts a list that was read with one item more than a page, which tells
// that another page exists.
func page[T any](items []T, size int, err error) ([]T, bool, error) {
	if len(items) > size {
		return items[:size], true, err
	}
	return items, false, err
}
