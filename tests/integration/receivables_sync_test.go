//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestReceivablesSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	ids := make(map[string]int64)
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: replicasync.JobKind(replica.Receivables), AccountID: account, IdempotencyKey: replicasync.JobKind(replica.Receivables)})
		if err != nil {
			t.Fatal(err)
		}
		ids[account] = id
	}
	window := make(chan string, 1)
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/contas-receber":
			params, _ := url.ParseQuery(req.RawQuery)
			if params.Get("limit") != "100" || params.Get("offset") != "0" {
				return nil, errors.New("incorrect page")
			}
			balance, updated := "12.34", "2026-01-02 10:00:00"
			if value := params.Get("dataAtualizacao"); value != "" {
				window <- value
				balance, updated = "10.25", "2026-01-03 10:00:00"
			}
			if account == secondReplicaAccount {
				balance = "15.90"
			}
			body = fmt.Sprintf(`{"itens":[{"id":42,"cliente":{"id":7},"situacao":"parcial","saldo":%s,"dataAtualizacao":%q}],"paginacao":{"limit":100,"offset":0,"total":1}}`, balance, updated)
		case "/contas-receber/42":
			body = `{"id":42,"cliente":{"id":7},"situacao":"parcial","valorPago":1.12,"categoria":{"id":10},"formaRecebimento":{"id":11}}`
		case "/contas-receber/42/recebimentos":
			body = `[]`
		case "/contatos/7":
			body = fmt.Sprintf(`{"id":7,"nome":%q}`, account)
		case "/formas-recebimento/11":
			body = `{"id":11,"nome":"Cash"}`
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
 WHERE account_id=$1 AND resource=$2 AND initial_load_done AND last_error IS NULL AND list_observed_at>$3`, account, replica.Receivables.Name, after).Scan(&latest); err == nil {
				waitDetailDrained(t, ctx, pool, account, replica.Receivables)
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var checkpoint string
		_ = pool.QueryRow(ctx, `SELECT checkpoint::text FROM jobs WHERE id=$1`, ids[account]).Scan(&checkpoint)
		t.Fatalf("sync did not finish for %s at %s", account, checkpoint)
		return time.Time{}
	}
	first := wait(firstReplicaAccount, time.Unix(0, 0))
	wait(secondReplicaAccount, time.Unix(0, 0))
	assert := func(account, balance string, day int) {
		t.Helper()
		tx, err := replica.BeginRead(ctx, pool, []string{account})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		var contact, gotBalance, paid string
		var count int
		var updated time.Time
		err = tx.QueryRow(ctx, `SELECT c.name,r.balance_amount::text,r.paid_amount::text,r.olist_updated_at,count(*) OVER ()
 FROM replica.receivables r JOIN replica.contacts c ON c.id=r.contact_id WHERE r.olist_id=42`).Scan(&contact, &gotBalance, &paid, &updated, &count)
		if err != nil || contact != account || gotBalance != balance || paid != "1.12" || count != 1 || !updated.Equal(time.Date(2026, 1, day, 13, 0, 0, 0, time.UTC)) {
			t.Fatalf("replica got contact %q, balance %q, paid %q, updated %v, rows %d: %v", contact, gotBalance, paid, updated, count, err)
		}
	}
	assert(firstReplicaAccount, "12.34", 2)
	assert(secondReplicaAccount, "15.90", 2)
	if _, err := pool.Exec(ctx, "UPDATE jobs SET next_run_at=statement_timestamp() WHERE id=$1", ids[firstReplicaAccount]); err != nil {
		t.Fatal(err)
	}
	wait(firstReplicaAccount, first)
	assert(firstReplicaAccount, "10.25", 3)
	select {
	case got := <-window:
		location, err := time.LoadLocation("America/Sao_Paulo")
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := time.ParseInLocation("2006-01-02 15:04:05", got, location)
		if err != nil || parsed.After(first.Add(-48*time.Hour)) || parsed.Before(first.Add(-48*time.Hour-time.Minute)) {
			t.Fatalf("incremental window %q: %v", got, err)
		}
	default:
		t.Fatal("sync did not send an incremental timestamp")
	}
	assert(secondReplicaAccount, "15.90", 2)
}
