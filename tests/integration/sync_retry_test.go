//go:build integration

package integration

import (
	"errors"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestRetryUnavailableResourceResetsOnlyRequestedJobs(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	service := replica.SyncedResource("services")
	kinds := []string{replicasync.JobKind(service), replicasync.DetailJobKind(service)}
	other := replicasync.JobKind(replica.Orders)
	if _, err := pool.Exec(ctx, `INSERT INTO jobs (kind,account_id,idempotency_key,state,payload,checkpoint,attempts,next_run_at,last_error)
 SELECT kind,account_id,kind,'dead','null','{}',1,now()+interval '7 days',$4
 FROM unnest($1::text[]) kind CROSS JOIN unnest(ARRAY[$2,$3]::uuid[]) account_id`, append(kinds, other), firstReplicaAccount, secondReplicaAccount, jobs.ResourceUnavailableReason); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,last_error) VALUES ($1,$2,$3)`, firstReplicaAccount, service.Name, jobs.ResourceUnavailableReason); err != nil {
		t.Fatal(err)
	}
	store := storage.New(pool, nil)
	sync := admin.NewSync(store)
	retry := func(slug string) error { return sync.RetryUnavailableResource(ctx, admin.Actor{}, slug, service.Name) }
	if err := retry("first"); !errors.Is(err, storage.ErrSyncNotUnavailable) {
		t.Fatalf("retry for inactive account: %v", err)
	}
	if err := retry("unknown"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("retry for missing account: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE accounts SET status='active' WHERE id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if err := retry("first"); err != nil {
		t.Fatal(err)
	}
	if err := retry("first"); !errors.Is(err, storage.ErrSyncNotUnavailable) {
		t.Fatalf("second retry: %v", err)
	}
	var total, reset, untouched int
	if err := pool.QueryRow(ctx, `SELECT count(*),
 count(*) FILTER (WHERE account_id=$1 AND kind=ANY($2) AND state='pending' AND next_run_at BETWEEN now()-interval '1 minute' AND now()
 AND attempts=0 AND checkpoint='{}' AND last_error=''),
 count(*) FILTER (WHERE (account_id<>$1 OR kind<>ALL($2)) AND state='dead' AND next_run_at>now() AND attempts=1 AND last_error=$3)
 FROM jobs`, firstReplicaAccount, kinds, jobs.ResourceUnavailableReason).Scan(&total, &reset, &untouched); err != nil || total != 6 || reset != 2 || untouched != 4 {
		t.Fatalf("jobs total %d, reset %d, untouched %d: %v", total, reset, untouched, err)
	}
	entries, err := store.ListAudit(ctx, storage.AuditFilter{Kind: "account"})
	if err != nil || len(entries) != 1 || entries[0].Action != "account.sync_retry" || entries[0].Target != firstReplicaAccount {
		t.Fatalf("audit = %+v: %v", entries, err)
	}
}
