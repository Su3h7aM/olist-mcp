package gateway

import (
	"testing"
)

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
