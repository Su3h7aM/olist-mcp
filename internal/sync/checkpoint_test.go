package sync

import (
	"encoding/json"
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

func TestPartitionedListProgress(t *testing.T) {
	var state Checkpoint
	var finished bool
	for index, test := range []struct{ offset, total, rows, position int64 }{
		{0, 3, 2, 0}, {2, 3, 1, 2}, {0, 0, 0, 3}, {0, 1, 1, 3},
	} {
		if offset := state.Offset - state.Partition.Base; offset != test.offset {
			t.Fatalf("page %d offset = %d, want %d", index, offset, test.offset)
		}
		var page replica.ListPage
		page.Items = make([]json.RawMessage, test.rows)
		page.Page.Total = test.total
		complete, err := state.advanceList(&page, test.offset, 3, false)
		if err != nil || page.Page.Offset != test.position || complete != (index == 3) {
			t.Fatalf("page %d position = %d, complete = %t: %v", index, page.Page.Offset, complete, err)
		}
		finished = complete
	}
	if !finished || state.Offset != 4 || state.Total != 4 {
		t.Fatalf("completed sweep: %+v", state)
	}
}
