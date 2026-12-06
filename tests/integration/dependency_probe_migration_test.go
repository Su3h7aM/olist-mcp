//go:build integration

package integration

import (
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestDependencyProbeMigrationPreservesUnavailableCoverage(t *testing.T) {
	pool := replicaDatabaseBefore(t, "084_replica_dependency_probes.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name,status) VALUES ($1,'first','First','active')`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	const resource = "product_change_logs"
	if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,last_error) VALUES ($1,$2,$3)`, firstReplicaAccount, resource, jobs.ResourceUnavailableReason); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	store := storage.New(pool, nil)
	coverage, err := store.ReplicaCoverage(ctx)
	if err != nil || len(coverage) != 1 || coverage[0].Resource != resource || coverage[0].LastError != jobs.ResourceUnavailableReason {
		t.Fatalf("migrated coverage = %+v: %v", coverage, err)
	}
	if err := store.RetryUnavailableResource(ctx, "first", resource, nil, storage.AuditEvent{Action: "account.sync_retry"}); err != nil {
		t.Fatal(err)
	}
	coverage, err = store.ReplicaCoverage(ctx)
	if err != nil || len(coverage) != 1 || coverage[0].LastError != "" {
		t.Fatalf("coverage after retry = %+v: %v", coverage, err)
	}
}
