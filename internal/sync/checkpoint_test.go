package sync

import (
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestEverySyncedResourceHasItsOwnJob(t *testing.T) {
	seen := map[string]bool{}
	for _, resource := range replica.SyncedResources() {
		kind := JobKind(resource)
		if kind == "" || seen[kind] {
			t.Errorf("resource %q has the job kind %q", resource.Name, kind)
		}
		seen[kind] = true
	}
}

func TestReportedTotal(t *testing.T) {
	at := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	for name, test := range map[string]struct {
		checkpoint Checkpoint
		known      bool
	}{
		"before the first page": {checkpoint: Checkpoint{Stage: StageList, Sweep: 1}},
		"listing":               {checkpoint: Checkpoint{Stage: StageList, Sweep: 1, Offset: 100, Total: 300}, known: true},
		"details":               {checkpoint: Checkpoint{Stage: StageDetail, Sweep: 1}, known: true},
		"between full cycles":   {checkpoint: Checkpoint{Sweep: 1, Total: 300, LastFull: at}, known: true},
		"restarted list":        {checkpoint: Checkpoint{Sweep: 1}},
		"changes only":          {checkpoint: Checkpoint{Stage: StageDetail, Offset: 5, Total: 5}},
	} {
		total, known := test.checkpoint.ReportedTotal()
		if known != test.known || known && total != test.checkpoint.Total {
			t.Errorf("%s: total %d, known %t", name, total, known)
		}
	}
}
