//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestFinancialReceiptsSync(t *testing.T) {
	t.Run("receivables", func(t *testing.T) {
		testFinancialReceiptsSync(t, replica.Receivables, replica.ReceivableReceipts, 42, "/contas-receber", "/contas-receber/42", "/contas-receber/42/recebimentos", "receivable_id")
	})
	t.Run("payables", func(t *testing.T) {
		testFinancialReceiptsSync(t, replica.Payables, replica.PayableReceipts, 42, "/contas-pagar", "/contas-pagar/42", "/contas-pagar/42/recebimentos", "payable_id")
	})
}

func testFinancialReceiptsSync(t *testing.T, parent, child replica.Resource, parentID int64, listPath, detailPath, receiptsPath, parentColumn string) {
	t.Helper()
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	ids := make(map[string]int64)
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: replicasync.JobKind(parent), AccountID: account, IdempotencyKey: replicasync.JobKind(parent)})
		if err != nil {
			t.Fatal(err)
		}
		ids[account] = id
	}

	var phase atomic.Int32
	var callsMu sync.Mutex
	calls := make(map[string]int)
	recordCall := func(account, path string) {
		callsMu.Lock()
		calls[account+" "+path]++
		callsMu.Unlock()
	}
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		recordCall(account, req.Path)
		var body string
		switch req.Path {
		case listPath:
			params, _ := url.ParseQuery(req.RawQuery)
			if params.Get("limit") != "100" || params.Get("offset") != "0" {
				return nil, fmt.Errorf("incorrect list parameters %v", params)
			}
			body = fmt.Sprintf(`{"itens":[{"id":%d,"situacao":"aberto"}],"paginacao":{"limit":100,"offset":0,"total":1}}`, parentID)
		case detailPath:
			body = fmt.Sprintf(`{"id":%d}`, parentID)
		case receiptsPath:
			paid := "1.12"
			if account == secondReplicaAccount {
				paid = "2.12"
			}
			if phase.Load() > 0 {
				return &olist.Response{Status: http.StatusNoContent}, nil
			} else {
				body = fmt.Sprintf(`[{"id":100,"data":"2026-01-02","idConta":"%d","tipo":1,"valorPago":%s,"valorTaxa":0.10,"valorJuro":0.20,"valorDesconto":0.30,"valorAcrescimo":0.40}]`, parentID, paid)
			}
		default:
			return nil, fmt.Errorf("unexpected sync path %s", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	finished := make(chan error, 1)
	go func() { finished <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		stop()
		if err := <-finished; err != nil {
			t.Error(err)
		}
	})

	wait := func(account string, after time.Time) time.Time {
		t.Helper()
		deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		for deadline.Err() == nil {
			var latest time.Time
			if err := pool.QueryRow(deadline, `SELECT list_observed_at FROM replica_coverage
  WHERE account_id=$1 AND resource=$2 AND initial_load_done AND last_error IS NULL AND list_observed_at>$3`, account, parent.Name, after).Scan(&latest); err == nil {
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var checkpoint string
		_ = pool.QueryRow(ctx, `SELECT checkpoint::text FROM jobs WHERE id=$1`, ids[account]).Scan(&checkpoint)
		t.Fatalf("sync did not finish for %s at %s", account, checkpoint)
		return time.Time{}
	}
	latest := wait(firstReplicaAccount, time.Unix(0, 0))
	waitDetailDrained(t, ctx, pool, firstReplicaAccount, parent)
	wait(secondReplicaAccount, time.Unix(0, 0))
	waitDetailDrained(t, ctx, pool, secondReplicaAccount, parent)

	assertReceipt := func(account, paid string) {
		t.Helper()
		tx, err := replica.BeginRead(ctx, pool, []string{account})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var gotPaid, day, receiptType, fee, interest, discount, addition string
		var count int
		err = tx.QueryRow(ctx, `SELECT r.paid_amount::text,r.date::text,r.type,r.fee_amount::text,
   r.interest_amount::text,r.discount_amount::text,r.addition_amount::text,count(*) OVER ()
  FROM `+child.Table()+` r JOIN `+parent.Table()+` p ON p.id=r.`+parentColumn+` AND p.account_id=r.account_id
  WHERE r.olist_id=100`).Scan(&gotPaid, &day, &receiptType, &fee, &interest, &discount, &addition, &count)
		if err != nil || gotPaid != paid || day != "2026-01-02" || receiptType != "1" || fee != "0.10" || interest != "0.20" || discount != "0.30" || addition != "0.40" || count != 1 {
			t.Fatalf("receipt row has paid=%q date=%q type=%q fee=%q interest=%q discount=%q addition=%q rows=%d: %v", gotPaid, day, receiptType, fee, interest, discount, addition, count, err)
		}
	}
	assertReceipt(firstReplicaAccount, "1.12")
	assertReceipt(secondReplicaAccount, "2.12")

	spec, ok := replica.ResourceByName(child.Name)
	if !ok || len(spec.Relations) != 1 {
		t.Fatalf("receipt registry entry %s is incomplete", child.Name)
	}
	relation := replica.Relation{
		SourceTable: child.Name, SourceColumn: spec.Relations[0].Column, TargetTable: parent.Name,
		TargetFields: map[string]string{"id": "bigint", "account_id": "uuid", "status": "text", "value": "numeric"},
	}
	if err := replica.CheckRelations(ctx, pool, []replica.Relation{relation}); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE `+child.Table()+` SET `+parentColumn+`=(SELECT id FROM `+parent.Table()+` WHERE account_id=$2 AND olist_id=$3)
  WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount, secondReplicaAccount, parentID)
	requireReplicaSQLState(t, err, "23503")

	forceDetailRefresh := func(after time.Time) time.Time {
		t.Helper()
		if _, err := pool.Exec(ctx, `UPDATE `+parent.Table()+` SET detail_checked_at=statement_timestamp()-interval '45 minutes' WHERE account_id=$1`, firstReplicaAccount); err != nil {
			t.Fatal(err)
		}
		detailKind := replicasync.DetailJobKind(parent)
		if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=jsonb_set(COALESCE(checkpoint,'{}'),'{LastRefresh}',to_jsonb(statement_timestamp()-interval '2 hours'))
 WHERE account_id=$1 AND kind=$2 AND idempotency_key=$2`, firstReplicaAccount, detailKind); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp()
 WHERE account_id=$1 AND (id=$2 OR (kind=$3 AND idempotency_key=$3))`, firstReplicaAccount, ids[firstReplicaAccount], detailKind); err != nil {
			t.Fatal(err)
		}
		latest := wait(firstReplicaAccount, after)
		waitDetailDrained(t, ctx, pool, firstReplicaAccount, parent)
		return latest
	}
	assertMissing := func(missed int, deleted bool) {
		t.Helper()
		var gotMissed int
		var gotDeleted bool
		err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM `+child.Table()+` WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount).Scan(&gotMissed, &gotDeleted)
		if err != nil || gotMissed != missed || gotDeleted != deleted {
			t.Fatalf("missing receipt: missed=%d deleted=%t, want missed=%d deleted=%t: %v", gotMissed, gotDeleted, missed, deleted, err)
		}
	}
	// The receipt route answers the whole set: one answer without the receipt
	// deletes it.
	phase.Store(1)
	forceDetailRefresh(latest)
	assertMissing(1, true)

	callsMu.Lock()
	defer callsMu.Unlock()
	if got := calls[firstReplicaAccount+" "+listPath]; got != 2 {
		t.Fatalf("first account list calls = %d, want 2", got)
	}
	if got := calls[secondReplicaAccount+" "+listPath]; got != 1 {
		t.Fatalf("second account list calls = %d, want 1", got)
	}
	if got := calls[firstReplicaAccount+" "+detailPath]; got != 2 {
		t.Fatalf("first account detail calls = %d, want 2", got)
	}
	if got := calls[firstReplicaAccount+" "+receiptsPath]; got != 2 {
		t.Fatalf("first account receipt calls = %d, want 2", got)
	}
	if got := calls[secondReplicaAccount+" "+receiptsPath]; got != 1 {
		t.Fatalf("second account receipt calls = %d, want 1", got)
	}
}
