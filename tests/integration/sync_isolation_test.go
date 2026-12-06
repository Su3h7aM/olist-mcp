//go:build integration

package integration

import (
	"slices"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestSyncScheduleContinuesAfterOneAccountFails(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `CREATE FUNCTION reject_first_account_jobs() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
  IF NEW.account_id = '`+firstReplicaAccount+`' THEN RAISE EXCEPTION 'fictional schedule failure'; END IF;
  RETURN NEW;
 END $$;
 CREATE TRIGGER reject_first_account_jobs BEFORE INSERT ON jobs FOR EACH ROW EXECUTE FUNCTION reject_first_account_jobs()`); err != nil {
		t.Fatal(err)
	}
	kind := replicasync.JobKind(replica.SyncedResource("orders"))
	var failed []string
	replicasync.ScheduleAccounts(ctx, jobs.NewQueue(pool), []string{firstReplicaAccount, secondReplicaAccount}, []string{kind},
		time.Now(), func(account string, _ error) { failed = append(failed, account) })
	var scheduled []string
	if err := pool.QueryRow(ctx, `SELECT array_agg(account_id::text) FROM jobs`).Scan(&scheduled); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(failed, []string{firstReplicaAccount}) || !slices.Equal(scheduled, []string{secondReplicaAccount}) {
		t.Fatalf("failed accounts %v, scheduled accounts %v", failed, scheduled)
	}
}
