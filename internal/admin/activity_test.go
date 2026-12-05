package admin

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// logStore is a fake access log; rows are in the order they were logged.
type logStore struct {
	ActivityStore
	rows    []storage.AccessLogEntry
	filters []storage.AccessLogFilter
}

func (s *logStore) ListAccessLogs(_ context.Context, filter storage.AccessLogFilter) ([]storage.AccessLogEntry, error) {
	s.filters = append(s.filters, filter)
	var result []storage.AccessLogEntry
	for _, row := range slices.Backward(s.rows) {
		if row.ID > filter.AfterID && (filter.UpToID == 0 || row.ID <= filter.UpToID) && len(result) < filter.Limit {
			result = append(result, row)
		}
	}
	return result, nil
}

func (s *logStore) LatestAccessLogID(context.Context) (int64, error) {
	if len(s.rows) == 0 {
		return 0, nil
	}
	return s.rows[len(s.rows)-1].ID, nil
}

func TestFollowKeepsTheNewestPage(t *testing.T) {
	at := func(id int64, second int) storage.AccessLogEntry {
		return storage.AccessLogEntry{ID: id, OccurredAt: time.Unix(int64(second), 0)}
	}
	ids := func(entries []storage.AccessLogEntry) (result []int64) {
		for _, entry := range entries {
			result = append(result, entry.ID)
		}
		return result
	}
	store := &logStore{}
	live, err := NewActivity(store, nil).Follow(t.Context(), storage.AccessLogFilter{AccountSlug: "empresa_01", OlderThanID: 4})
	if err != nil || len(live.Window()) != 0 {
		t.Fatalf("empty log = %v %v", live.Window(), err)
	}
	store.rows = append(store.rows, at(1, 10), at(2, 30))
	if changed, err := live.Poll(t.Context()); err != nil || !changed || !slices.Equal(ids(live.Window()), []int64{2, 1}) {
		t.Fatalf("first rows = %v %v %v", changed, ids(live.Window()), err)
	}
	if changed, err := live.Poll(t.Context()); err != nil || changed {
		t.Fatalf("nothing new = %v %v", changed, err)
	}
	// A slow request is logged last but started first.
	store.rows = append(store.rows, at(3, 20))
	if changed, _ := live.Poll(t.Context()); !changed || !slices.Equal(ids(live.Window()), []int64{2, 3, 1}) {
		t.Fatalf("slow request = %v", ids(live.Window()))
	}
	for id := range int64(RequestPageSize) {
		store.rows = append(store.rows, at(id+4, int(id)+100))
	}
	if changed, _ := live.Poll(t.Context()); !changed || len(live.Window()) != RequestPageSize || live.Window()[0].ID != RequestPageSize+3 {
		t.Fatalf("window = %d rows, first %d", len(live.Window()), live.Window()[0].ID)
	}
	last := store.filters[len(store.filters)-1]
	if last.AccountSlug != "empresa_01" || last.AfterID != 3 || last.OlderThanID != 0 {
		t.Fatalf("poll filter = %+v", last)
	}
}

type auditStore struct {
	ActivityStore
	filter storage.AuditFilter
	rows   int
}

func (s *auditStore) ListAudit(_ context.Context, filter storage.AuditFilter) ([]storage.AuditEntry, error) {
	s.filter = filter
	return make([]storage.AuditEntry, min(s.rows, filter.Limit)), nil
}

func TestAuditForwardsFilterAndPages(t *testing.T) {
	store := &auditStore{rows: AuditPageSize + 1}
	filter := storage.AuditFilter{Kind: "account", Actor: "operator", OlderThanID: 80}
	entries, older, err := NewActivity(store, nil).Audit(t.Context(), filter)
	if err != nil || len(entries) != AuditPageSize || !older {
		t.Fatalf("audit returned %d entries, older=%t, err=%v", len(entries), older, err)
	}
	want := filter
	want.Limit = AuditPageSize + 1
	if store.filter != want {
		t.Fatalf("filter = %+v, want %+v", store.filter, want)
	}

	store.rows = AuditPageSize
	entries, older, err = NewActivity(store, nil).Audit(t.Context(), filter)
	if err != nil || len(entries) != AuditPageSize || older {
		t.Fatalf("exact page audit returned %d entries, older=%t, err=%v", len(entries), older, err)
	}
}
