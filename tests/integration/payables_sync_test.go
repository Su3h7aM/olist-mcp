//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestPayablesSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var phase atomic.Int32
	details := make(chan string, 10)
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/contas-pagar":
			params, _ := url.ParseQuery(req.RawQuery)
			if len(params) != 2 || params.Get("limit") != "100" || params.Get("offset") != "0" {
				return nil, fmt.Errorf("unexpected full scan parameters %v", params)
			}
			items := `{"id":2,"situacao":"aberto","cliente":{"id":7},"saldo":7.25}`
			total := 1
			if account == secondReplicaAccount || phase.Load() < 2 {
				items = `{"id":1,"situacao":"pago","cliente":{"id":7},"data":"2026-11-20"},` + items
				total = 2
			}
			body = fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, items, total)
		case "/contas-pagar/1", "/contas-pagar/2":
			id := req.Path[len(req.Path)-1:]
			if account == firstReplicaAccount && phase.Load() >= 2 && id == "1" {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			if account == firstReplicaAccount {
				details <- id
			}
			paid := "1.12"
			if account == secondReplicaAccount {
				paid = "2.12"
			} else if phase.Load() >= 1 {
				paid = "1.34"
			}
			body = fmt.Sprintf(`{"id":%s,"contato":{"id":7},"categoria":{"id":8},"formaPagamento":{"id":5,"nome":"Fictional payment form"},"valorPago":%s}`, id, paid)
		case "/contas-pagar/1/recebimentos", "/contas-pagar/2/recebimentos":
			body = `[]`
		case "/contatos/7":
			body = fmt.Sprintf(`{"id":7,"nome":%q}`, account)
		default:
			return nil, fmt.Errorf("unexpected sync path %s", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	ids := make(map[string]int64)
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: replicasync.JobKind(replica.Payables), AccountID: account, IdempotencyKey: replicasync.JobKind(replica.Payables)})
		if err != nil {
			t.Fatal(err)
		}
		ids[account] = id
	}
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
			if err := pool.QueryRow(deadline, `SELECT c.list_observed_at FROM replica_coverage c JOIN jobs j ON j.id=$4
 WHERE c.account_id=$1 AND c.resource=$2 AND c.initial_load_done AND c.last_error IS NULL AND c.list_observed_at>$3
 AND j.next_run_at > statement_timestamp()+interval '1 minute'`, account, replica.Payables.Name, after, ids[account]).Scan(&latest); err == nil {
				waitDetailDrained(t, ctx, pool, account, replica.Payables)
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var checkpoint string
		_ = pool.QueryRow(ctx, `SELECT checkpoint::text FROM jobs WHERE id=$1`, ids[account]).Scan(&checkpoint)
		t.Fatalf("sync did not finish after %v at %s", after, checkpoint)
		return time.Time{}
	}
	initial := wait(firstReplicaAccount, time.Unix(0, 0))
	wait(secondReplicaAccount, time.Unix(0, 0))
	var order []string
	for len(details) > 0 {
		order = append(order, <-details)
	}
	if !reflect.DeepEqual(order, []string{"1", "2"}) {
		t.Fatalf("initial detail order = %v, want [1 2]", order)
	}
	assertRow := func(account, wantPaid string) {
		t.Helper()
		tx, err := replica.BeginRead(ctx, pool, []string{account})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var name, paid, balance string
		var formCode, total int
		var paymentTypeExists bool
		err = tx.QueryRow(ctx, `SELECT c.name,p.payment_form_code,p.paid_amount::text,p.balance_amount::text,count(*) OVER (),
 EXISTS (SELECT FROM replica.payment_forms WHERE olist_id=p.payment_form_code)
 FROM replica.payables p JOIN replica.contacts c ON c.id=p.contact_id WHERE p.olist_id=2`).Scan(&name, &formCode, &paid, &balance, &total, &paymentTypeExists)
		if err != nil || name != account || formCode != 5 || paymentTypeExists || paid != wantPaid || balance != "7.25" || total != 1 {
			t.Fatalf("payable row has contact %q, form code %d, payment type exists %t, paid %q, balance %q, rows %d: %v", name, formCode, paymentTypeExists, paid, balance, total, err)
		}
	}
	assertRow(firstReplicaAccount, "1.12")
	assertRow(secondReplicaAccount, "2.12")
	_, err = pool.Exec(ctx, `UPDATE replica.payables SET contact_id=(SELECT id FROM replica.contacts WHERE account_id=$2 AND olist_id=7)
 WHERE account_id=$1 AND olist_id=2`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
	advance := func(after time.Time, next int32) time.Time {
		t.Helper()
		phase.Store(next)
		if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE id=$1`, ids[firstReplicaAccount]); err != nil {
			t.Fatal(err)
		}
		return wait(firstReplicaAccount, after)
	}
	if _, err := pool.Exec(ctx, `UPDATE replica.payables SET detail_checked_at=statement_timestamp()-interval '45 minutes'
  -CASE WHEN olist_id=1 THEN interval '1 minute' ELSE interval '0' END
 WHERE account_id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	latest := advance(initial, 1)
	assertRow(firstReplicaAccount, "1.12")
	if len(details) != 0 {
		t.Fatal("an immediate list scan fetched unchanged details")
	}
	var lagSeconds float64
	if err := pool.QueryRow(ctx, `SELECT extract(epoch from lag) FROM replica_coverage WHERE account_id=$1 AND resource=$2`, firstReplicaAccount, replica.Payables.Name).Scan(&lagSeconds); err != nil || lagSeconds >= replica.Payables.Cadence.List.Seconds() {
		t.Fatalf("coverage list lag exceeded the sync interval: %v, %v", lagSeconds, err)
	}
	counts, err := storage.New(pool, nil).ReplicaCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, count := range counts {
		if count.AccountID == firstReplicaAccount && count.Resource == replica.Payables.Name {
			if count.OldestDetailCheck == nil || time.Since(*count.OldestDetailCheck) < 45*time.Minute {
				t.Fatalf("oldest detail check: %v", count.OldestDetailCheck)
			}
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE replica.payables SET detail_checked_at=detail_checked_at-$2::interval
 WHERE account_id=$1`, firstReplicaAccount, replica.Payables.Cadence.DetailRound); err != nil {
		t.Fatal(err)
	}
	latest = advance(latest, 1)
	assertRow(firstReplicaAccount, "1.34")
	if len(details) != 2 || <-details != "1" || <-details != "2" {
		t.Fatal("rolling refresh did not check the oldest detail before an open one")
	}
	assertRow(secondReplicaAccount, "2.12")
	for scan := 1; scan <= 2; scan++ {
		latest = advance(latest, int32(scan+1))
		var missed int
		var deleted bool
		err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.payables WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount).Scan(&missed, &deleted)
		if err != nil || missed != scan || deleted != (scan == 2) {
			t.Fatalf("scan %d: missed=%d deleted=%t: %v", scan, missed, deleted, err)
		}
	}
}
