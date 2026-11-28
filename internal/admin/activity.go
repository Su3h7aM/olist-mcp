package admin

import (
	"context"
	"time"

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
	LatestAccessLogID(context.Context) (int64, error)
	UsageByCredential(context.Context, time.Time) ([]storage.Usage, error)
	UsageByAccount(context.Context, time.Time) ([]storage.Usage, error)
	ListAudit(context.Context, int64, int) ([]storage.AuditEntry, error)
}

// Activity implements the monitoring use cases: the access log (D0046), usage
// and the audit trail (D0045). It changes nothing.
type Activity struct{ store ActivityStore }

// NewActivity creates an activity service backed by store.
func NewActivity(store ActivityStore) *Activity { return &Activity{store: store} }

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

// Usage is the summary of the requests of a period.
type Usage struct {
	Credentials, Accounts []storage.Usage
}

// Usage summarizes the requests since a time per credential and per account.
func (a *Activity) Usage(ctx context.Context, since time.Time) (Usage, error) {
	credentials, err := a.store.UsageByCredential(ctx, since)
	if err != nil {
		return Usage{}, err
	}
	accounts, err := a.store.UsageByAccount(ctx, since)
	return Usage{Credentials: credentials, Accounts: accounts}, err
}

// Audit returns one page of administrative actions, newest first, older than
// beforeID when it is set, and whether older actions exist.
func (a *Activity) Audit(ctx context.Context, beforeID int64) ([]storage.AuditEntry, bool, error) {
	entries, err := a.store.ListAudit(ctx, beforeID, AuditPageSize+1)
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
