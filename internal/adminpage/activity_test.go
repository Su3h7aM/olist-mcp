package adminpage

import (
	"strings"
	"testing"
	"time"
)

func TestPersistedSyncStatus(t *testing.T) {
	accounts := []Account{{ID: "a", Activity: []SyncStatus{
		{Endpoint: "orders", Stage: 2, State: "error", RowsDone: 4, ExpectedTotal: 10, LastSuccessAt: "2025-01-01T00:00:00Z", LastError: "failed", NextAttemptAt: "2025-01-03T00:00:00Z", UpdatedAt: "2025-01-02T00:00:00Z"},
		{Endpoint: "products", State: "running", UpdatedAt: "2025-01-04T00:00:00Z"},
	}}}
	got := rows(accounts, time.Time{})
	if len(got) != 2 || got[0].Resource != "orders" || got[0].Phase != "2" || got[0].Progress != "4 / 10 rows" || got[0].LastError != "failed" || got[0].RunningFor != "2025-01-03T00:00:00Z" || got[0].LastDuration != "2025-01-02T00:00:00Z" {
		t.Fatalf("rows = %+v", got)
	}
	summary := summaries(accounts, time.Time{})
	if len(summary) != 1 || !strings.Contains(summary[0].Cycle, "2025-01-04T00:00:00Z") {
		t.Fatalf("summary = %+v", summary)
	}
}
