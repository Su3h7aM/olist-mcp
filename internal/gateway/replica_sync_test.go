package gateway

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"maps"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func TestDeferredJobWritesOneDebugLine(t *testing.T) {
	var out bytes.Buffer
	logDeferral(telemetry.NewLogger(&out, slog.LevelDebug))(
		jobs.Job{AccountID: "fictional-account", Kind: "sync-orders"}, &jobs.Deferral{})
	var line map[string]any
	// Unmarshal fails on more than one line.
	if err := json.Unmarshal(out.Bytes(), &line); err != nil {
		t.Fatalf("log %q: %v", out.String(), err)
	}
	delete(line, "time")
	want := map[string]any{"level": "DEBUG", "msg": "replica sync job deferred",
		"account_id": "fictional-account", "kind": "sync-orders", "reason": "account budget wait"}
	if !maps.Equal(line, want) {
		t.Fatalf("log line = %v, want %v", line, want)
	}
}

func TestSyncWorkersFitTheDatabasePool(t *testing.T) {
	for _, tc := range []struct {
		connections int32
		workers     int
	}{{1, 0}, {2, 1}, {7, 3}, {16, replicaSyncWorkers}, {200, replicaSyncWorkers}} {
		if got := syncWorkers(tc.connections); got != tc.workers {
			t.Errorf("syncWorkers(%d) = %d, want %d", tc.connections, got, tc.workers)
		}
	}
}
