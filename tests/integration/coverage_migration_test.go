//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestDetailFreshnessMigrationKeepsJobsAndCoverage(t *testing.T) {
	pool := replicaDatabaseBefore(t, "026_detail_freshness.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, "INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')", firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	oldKeys := []string{"pedido", "conta_receber", "contato", "produto", "conta_pagar", "seller", "deposit"}
	if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,last_sync,list_observed_at,lag,initial_load_done)
 SELECT $1,resource,statement_timestamp(),statement_timestamp()-interval '2 minutes',interval '24 hours',true FROM unnest($2::text[]) resource`, firstReplicaAccount, oldKeys); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.orders (account_id,olist_id,detail,raw,revision)
 VALUES ($1,7,'{"id":7,"numeroPedido":123}','{"id":7,"numeroPedido":123}',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	const legacyKind = "sync-payables"
	const checkpoint = `{"Stage":"detail","Sweep":21,"Offset":1551,"Total":1551}`
	queue := jobs.NewQueue(pool)
	id, err := queue.Enqueue(ctx, jobs.Request{Kind: legacyKind, AccountID: firstReplicaAccount, IdempotencyKey: legacyKind})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=$2 WHERE id=$1`, id, checkpoint); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	store := storage.New(pool, nil)
	coverage, err := store.ReplicaCoverage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(coverage) != len(oldKeys) {
		t.Fatalf("coverage row count = %d, want %d", len(coverage), len(oldKeys))
	}
	for _, row := range coverage {
		if replica.SyncedResource(row.Resource).Name == "" || !row.InitialLoadDone || row.ListObservedAt == nil {
			t.Fatalf("migrated coverage = %+v", row)
		}
		if row.Resource == replica.Payables.Name && (row.Lag == nil || *row.Lag != 2*time.Minute) {
			t.Fatalf("migrated payable list lag = %v", row.Lag)
		}
	}
	var pending bool
	if err := pool.QueryRow(ctx, `SELECT detail_pending FROM replica.orders WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount).Scan(&pending); err != nil || !pending {
		t.Fatalf("legacy order queued for typed backfill = %t: %v", pending, err)
	}
	var sameJob bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM jobs WHERE id=$1 AND kind=$2 AND idempotency_key=$2 AND checkpoint=$3)`, id, replicasync.JobKind(replica.Payables), checkpoint).Scan(&sameJob); err != nil || !sameJob {
		t.Fatalf("existing payable job and checkpoint preserved = %t: %v", sameJob, err)
	}
}

func replicaDatabaseBefore(t *testing.T, stop string) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, createDatabase(t, ctx, dsn))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := pool.Exec(ctx, "CREATE TABLE schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("..", "..", "internal", "storage", "migrations")
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		name := file.Name()
		if name >= stop {
			break
		}
		applyReplicaMigration(t, pool, name)
	}
	return pool
}

func applyReplicaMigration(t *testing.T, pool *pgxpool.Pool, name string) {
	t.Helper()
	ctx := t.Context()
	body, err := os.ReadFile(filepath.Join("..", "..", "internal", "storage", "migrations", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, string(body)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO schema_migrations (name) VALUES ($1)", name)
		return err
	}); err != nil {
		t.Fatalf("apply %s: %v", name, err)
	}
}
