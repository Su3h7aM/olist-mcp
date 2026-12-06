package admin

import (
	"cmp"
	"context"
	"slices"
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
	// ActivityStore gives the reads that need no rule of their own.
	ActivityStore
	budgets *ratelimit.Registry
}

// NewActivity creates an activity service backed by store.
func NewActivity(store ActivityStore, budgets *ratelimit.Registry) *Activity {
	return &Activity{ActivityStore: store, budgets: budgets}
}

// Requests returns one page of the access log, newest first, and whether older
// requests match too.
func (a *Activity) Requests(ctx context.Context, filter storage.AccessLogFilter) ([]storage.AccessLogEntry, bool, error) {
	filter.Limit = RequestPageSize + 1
	entries, err := a.ListAccessLogs(ctx, filter)
	return page(entries, RequestPageSize, err)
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
	credentials, err := a.UsageByCredential(ctx, since)
	if err != nil {
		return Usage{}, err
	}
	byAccount, err := a.UsageByAccount(ctx, since)
	if err != nil {
		return Usage{}, err
	}
	list, err := a.AccountSummaries(ctx)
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
	entries, err := a.ListAudit(ctx, filter)
	return page(entries, AuditPageSize, err)
}

// LiveRequests follows the access log for one filter. It keeps the newest page
// of matching requests.
type LiveRequests struct {
	store  ActivityStore
	filter storage.AccessLogFilter
	// last is the ID of the last logged row that was looked at.
	last   int64
	window []storage.AccessLogEntry
}

// Follow starts a live view of the requests that match filter, with the newest
// matching page already loaded.
func (a *Activity) Follow(ctx context.Context, filter storage.AccessLogFilter) (*LiveRequests, error) {
	filter.Limit = RequestPageSize
	filter.AfterID, filter.UpToID, filter.OlderThanID = 0, 0, 0
	live := &LiveRequests{store: a.ActivityStore, filter: filter}
	last, err := a.LatestAccessLogID(ctx)
	if err != nil {
		return nil, err
	}
	current := filter
	current.UpToID = last
	if live.window, err = a.ListAccessLogs(ctx, current); err != nil {
		return nil, err
	}
	live.last = last
	return live, nil
}

// Window returns the newest matching requests, newest first.
func (l *LiveRequests) Window() []storage.AccessLogEntry { return l.window }

// Poll reads the requests logged since the last call. It reports whether the
// window changed.
func (l *LiveRequests) Poll(ctx context.Context) (bool, error) {
	latest, err := l.store.LatestAccessLogID(ctx)
	if err != nil || latest <= l.last {
		return false, err
	}
	next := l.filter
	next.AfterID, next.UpToID = l.last, latest
	added, err := l.store.ListAccessLogs(ctx, next)
	if err != nil {
		return false, err
	}
	l.last = latest
	if len(added) == 0 {
		return false, nil
	}
	// A request is logged when it ends, so a slow one sorts below requests
	// that started after it.
	merged := append(added, l.window...)
	slices.SortFunc(merged, func(a, b storage.AccessLogEntry) int {
		return cmp.Or(b.OccurredAt.Compare(a.OccurredAt), cmp.Compare(b.ID, a.ID))
	})
	merged = slices.CompactFunc(merged, func(a, b storage.AccessLogEntry) bool { return a.ID == b.ID })
	l.window = merged[:min(len(merged), RequestPageSize)]
	return true, nil
}

// page cuts a list that was read with one item more than a page, which tells
// that another page exists.
func page[T any](items []T, size int, err error) ([]T, bool, error) {
	if len(items) > size {
		return items[:size], true, err
	}
	return items, false, err
}
