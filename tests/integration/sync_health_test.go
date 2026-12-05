//go:build integration

package integration

import (
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// pendingAt reads when one order started to wait for its detail.
func pendingAt(t *testing.T, pool *pgxpool.Pool, id int64) *time.Time {
	t.Helper()
	var since *time.Time
	if err := pool.QueryRow(t.Context(), `SELECT detail_pending_at FROM replica.orders WHERE account_id=$1 AND olist_id=$2`,
		firstReplicaAccount, id).Scan(&since); err != nil {
		t.Fatal(err)
	}
	return since
}

func orderCounts(t *testing.T, pool *pgxpool.Pool) storage.ReplicaCount {
	t.Helper()
	counts, err := storage.New(pool, nil).ReplicaCounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	at := slices.IndexFunc(counts, func(c storage.ReplicaCount) bool {
		return c.AccountID == firstReplicaAccount && c.Resource == replica.Orders.Name
	})
	if at < 0 {
		t.Fatalf("no order counts: %+v", counts)
	}
	return counts[at]
}

func TestPendingDetailTimeFollowsTheWait(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, firstReplicaAccount); err != nil {
			t.Fatal(err)
		}
	}
	// A list store marks the row pending with an upsert, as the sync does.
	const list = `INSERT INTO replica.orders AS p (account_id,olist_id,raw,revision,list_item,detail_pending)
 VALUES ($1,1,'{}',1,'{}',true) ON CONFLICT (account_id,olist_id) DO UPDATE SET list_item=excluded.list_item,
 detail_pending=p.detail_pending OR excluded.detail_pending`
	exec(list)
	first := pendingAt(t, pool, 1)
	if first == nil {
		t.Fatal("a new pending row has no time")
	}
	exec(list)
	if again := pendingAt(t, pool, 1); again == nil || !again.Equal(*first) {
		t.Fatalf("a second list changed the time: %v, %v", first, again)
	}
	// Only listed rows wait, as in the pending count.
	exec(`INSERT INTO replica.orders (account_id,olist_id,raw,revision,detail_pending) VALUES ($1,2,'{}',1,true)`)
	if since := pendingAt(t, pool, 2); since != nil {
		t.Fatalf("a row outside the list waits since %v", since)
	}
	if count := orderCounts(t, pool); count.OldestPending == nil || !count.OldestPending.Equal(*first) || count.Pending != 1 {
		t.Fatalf("counts = %+v", count)
	}
	exec(`UPDATE replica.orders SET detail='{}',detail_pending=false WHERE account_id=$1 AND olist_id=1`)
	if since := pendingAt(t, pool, 1); since != nil {
		t.Fatalf("a loaded row waits since %v", since)
	}
	if count := orderCounts(t, pool); count.OldestPending != nil {
		t.Fatalf("counts after the load = %+v", count)
	}
	exec(`UPDATE replica.orders SET detail_pending=true WHERE account_id=$1 AND olist_id=1`)
	if since := pendingAt(t, pool, 1); since == nil || !since.After(*first) {
		t.Fatalf("a new wait kept the old time: %v", since)
	}
	exec(`UPDATE replica.orders SET deleted_at=statement_timestamp() WHERE account_id=$1 AND olist_id=1`)
	if since := pendingAt(t, pool, 1); since != nil {
		t.Fatalf("a deleted row waits since %v", since)
	}
}

// Every resource with a detail stage needs the column that the counts read.
func TestPendingDetailTimeCoversEveryDetailResource(t *testing.T) {
	pool := newOrderReplicaPool(t)
	for _, resource := range replica.SyncedResources() {
		if !resource.HasDetailStage() {
			continue
		}
		var readable bool
		if err := pool.QueryRow(t.Context(), `SELECT has_column_privilege('gateway_replica_reader',$1,'detail_pending_at','SELECT')`, resource.Table()).Scan(&readable); err != nil || readable {
			t.Errorf("%s: pending time is readable: %t, %v", resource.Name, readable, err)
		}
		var tracked bool
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_trigger
 WHERE tgrelid=$1::regclass AND tgname='track_pending_detail')`, resource.Table()).Scan(&tracked); err != nil || !tracked {
			t.Errorf("%s: tracked %t, %v", resource.Name, tracked, err)
		}
	}
	var guarded bool
	if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT FROM pg_trigger
 WHERE tgrelid='replica.orders'::regclass AND tgname='track_pending_detail_change' AND tgqual IS NOT NULL)`).Scan(&guarded); err != nil || !guarded {
		t.Fatalf("pending time update trigger is not guarded: %t, %v", guarded, err)
	}
	if _, err := storage.New(pool, nil).ReplicaCounts(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestPendingDetailTimeMigrationStartsExistingWaits(t *testing.T) {
	pool := replicaDatabaseBefore(t, "073_detail_pending_at.sql")
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First')`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.orders (account_id,olist_id,raw,revision,list_item,detail,detail_pending)
 VALUES ($1,1,'{}',1,'{}',NULL,true),($1,2,'{}',1,'{}','{}',false)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Minute)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if since := pendingAt(t, pool, 1); since == nil || since.Before(before) {
		t.Errorf("pending row: %v", since)
	}
	loadedAt := pendingAt(t, pool, 2)
	if loadedAt == nil || loadedAt.Before(before) {
		t.Fatalf("loaded row upgrade time: %v", loadedAt)
	}
	if count := orderCounts(t, pool); count.Pending != 1 || count.OldestPending == nil {
		t.Fatalf("counts after upgrade: %+v", count)
	}
	if _, err := pool.Exec(ctx, `SELECT pg_sleep(0.01)`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE replica.orders SET detail_pending=true WHERE account_id=$1 AND olist_id=2`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if since := pendingAt(t, pool, 2); since == nil || !since.After(*loadedAt) {
		t.Errorf("new wait after upgrade: %v", since)
	}
}

func TestSyncJobsReportDeadAndFailedJobs(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	list, detail := replicasync.JobKind(replica.Orders), replicasync.DetailJobKind(replica.Orders)
	for _, kind := range []string{list, detail} {
		if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
			t.Fatal(err)
		}
	}
	// A job with another key is not a scheduled job.
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: list, AccountID: firstReplicaAccount, IdempotencyKey: "once"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET state='dead',last_error='handler failed' WHERE kind=$1 AND idempotency_key=$1`, detail); err != nil {
		t.Fatal(err)
	}
	saved, err := storage.New(pool, nil).SyncJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(saved, func(a, b storage.SyncJob) int { return len(a.Kind) - len(b.Kind) })
	if len(saved) != 2 || saved[0].Kind != list || saved[0].Dead || saved[0].LastError != "" || saved[0].Checkpoint != nil ||
		saved[1].Kind != detail || !saved[1].Dead || saved[1].LastError != "handler failed" || saved[1].AccountID != firstReplicaAccount {
		t.Fatalf("jobs = %+v", saved)
	}
}
