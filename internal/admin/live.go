package admin

import (
	"cmp"
	"context"
	"slices"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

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
	live := &LiveRequests{store: a.store, filter: filter}
	last, err := a.store.LatestAccessLogID(ctx)
	if err != nil {
		return nil, err
	}
	current := filter
	current.UpToID = last
	if live.window, err = a.store.ListAccessLogs(ctx, current); err != nil {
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
