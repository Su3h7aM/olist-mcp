//go:build integration

package integration

import (
	"context"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// A 403 on a separate endpoint of a parent skips only that read: the parent
// detail is stored, the parent has no backoff and the refused resource records
// the reason.
func TestRefusedDependencyKeepsParent(t *testing.T) {
	for _, tc := range []struct {
		name            string
		parent          replica.Resource
		list, detail    string
		refused         string
		body, dependent string
	}{
		{
			name: "child collection", parent: replica.SyncedResource("receivables"), list: "/contas-receber", detail: "/contas-receber/1",
			refused: "/contas-receber/1/recebimentos", body: `{"id":1}`, dependent: "receivable_receipts",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool := newOrderReplicaPool(t)
			ctx := t.Context()
			var refusals int
			handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
				switch req.Path {
				case tc.list:
					return &olist.Response{Status: 200, Body: []byte(`{"itens":[{"id":1,"numeroPedido":1}],"paginacao":{"limit":100,"offset":0,"total":1}}`)}, nil
				case tc.detail:
					return &olist.Response{Status: 200, Body: []byte(tc.body)}, nil
				case tc.refused:
					refusals++
					return &olist.Response{Status: 403}, nil
				}
				t.Errorf("unexpected path %q", req.Path)
				return &olist.Response{Status: 404}, nil
			})
			list, detail := replicasync.JobKind(tc.parent), replicasync.DetailJobKind(tc.parent)
			if _, err := jobs.NewQueue(pool).Enqueue(ctx, jobs.Request{Kind: list, AccountID: firstReplicaAccount, IdempotencyKey: list}); err != nil {
				t.Fatal(err)
			}
			runBackoffSteps(t, pool, handlers, list, 2)
			runBackoffSteps(t, pool, handlers, detail, 1)
			var pending bool
			var failures int
			var retryAt time.Time
			var jobError string
			if err := pool.QueryRow(ctx, `SELECT detail_pending,
 (SELECT count(*) FROM replica_row_failures WHERE account_id=$1),
 (SELECT retry_at FROM replica_dependency_probes WHERE account_id=$1 AND resource=$2),
 (SELECT last_error FROM jobs WHERE account_id=$1 AND kind=$3)
 FROM `+tc.parent.Table()+` WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount, tc.dependent, detail).Scan(&pending, &failures, &retryAt, &jobError); err != nil {
				t.Fatal(err)
			}
			if refusals != 1 || pending || failures != 0 || jobError != "" || time.Until(retryAt) < jobs.ResourceProbeInterval-time.Minute {
				t.Fatalf("refusals %d, parent pending %t, row failures %d, job error %q, %s retry at %v",
					refusals, pending, failures, jobError, tc.dependent, retryAt)
			}
			recheck := func() {
				t.Helper()
				if _, err := pool.Exec(ctx, `UPDATE `+tc.parent.Table()+` SET detail_pending=true WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount); err != nil {
					t.Fatal(err)
				}
				runBackoffSteps(t, pool, handlers, detail, 1)
			}
			recheck()
			if refusals != 1 {
				t.Fatalf("refused dependency called again during backoff: %d calls", refusals)
			}
			if _, err := pool.Exec(ctx, `UPDATE accounts SET status='active' WHERE id=$1`, firstReplicaAccount); err != nil {
				t.Fatal(err)
			}
			status := admin.NewSync(storage.New(pool, nil))
			if err := status.RetryUnavailableResource(ctx, admin.Actor{}, "first", tc.dependent); err != nil {
				t.Fatal(err)
			}
			recheck()
			if refusals != 2 {
				t.Fatalf("expected another probe after retry or expiry: %d calls", refusals)
			}

		})
	}
}
