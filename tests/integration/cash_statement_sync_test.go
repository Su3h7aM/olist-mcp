//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestCashAndBankStatementSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var omit atomic.Bool
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/caixa", "/extratos-bancarios":
			query, err := url.ParseQuery(req.RawQuery)
			if err != nil || query.Get("limit") != "100" || query.Get("offset") != "0" {
				return nil, fmt.Errorf("invalid list pagination: %q", req.RawQuery)
			}
			if omit.Load() && account == firstReplicaAccount {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
			} else if req.Path == "/caixa" {
				body = `{"itens":[{"id":7,"historico":"Listed cash","data":"2026-11-29","valor":1.25,"tipo":"C","conta":{"id":3},"contato":{"id":4}}],"paginacao":{"limit":100,"offset":0,"total":1}}`
			} else {
				body = `{"itens":[{"id":7,"arquivo":"listed.ofx","data":"2026-11-29","conta":{"id":3},"totalLancamentos":1,"totalLancamentosConciliados":1}],"paginacao":{"limit":100,"offset":0,"total":1}}`
			}
		case "/caixa/7":
			if omit.Load() && account == firstReplicaAccount {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			body = `{"id":7,"historico":"Detailed cash","dataCompetencia":"2026-11","valor":12.5001,"tipo":"D","conta":{"id":3,"descricao":"Main"},"categoria":{"id":5},"marcadores":[{"descricao":"Review"}],"anexos":[{"id":null,"url":"https://example.test/file","externo":true}]}`
		case "/extratos-bancarios/7":
			if omit.Load() && account == firstReplicaAccount {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			body = `{"id":7,"arquivo":"detailed.ofx","conta":{"id":3},"movimentacoes":[{"id":9,"data":"2026-11-29","historico":"Transfer","valor":12.5001,"tipo":"C","situacao":2,"contato":{"id":4},"categoria":{"id":5},"lancamentoCaixa":{"id":7}}]}`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	run := func(account, name string, after time.Time) time.Time {
		t.Helper()
		kind := replicasync.JobKind(replica.SyncedResource(name))
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind})
		if err != nil {
			t.Fatal(err)
		}
		if !after.IsZero() {
			if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE id=$1`, id); err != nil {
				t.Fatal(err)
			}
		}
		deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		for deadline.Err() == nil {
			var latest time.Time
			if err := pool.QueryRow(deadline, `SELECT list_observed_at FROM replica_coverage WHERE account_id=$1 AND resource=$2
 AND initial_load_done AND list_observed_at > $3`, account, name, after).Scan(&latest); err == nil {
				waitDetailDrained(t, ctx, pool, account, replica.SyncedResource(name))
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state string
		var checkpoint []byte
		_ = pool.QueryRow(ctx, `SELECT state,checkpoint FROM jobs WHERE id=$1`, id).Scan(&state, &checkpoint)
		t.Fatalf("%s sync did not finish: state %s, checkpoint %s", kind, state, checkpoint)
		return time.Time{}
	}

	listRevision, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	bankSync := run(firstReplicaAccount, "bank_statements", time.Time{})
	var embedded bool
	if err := pool.QueryRow(ctx, `SELECT c.olist_id=7 AND c.detail IS NULL FROM replica.bank_statement_movements m
 JOIN replica.cash_entries c ON c.id=m.cash_entry_id WHERE m.account_id=$1 AND m.olist_id=9`, firstReplicaAccount).Scan(&embedded); err != nil || !embedded {
		t.Fatalf("movement did not link the embedded cash entry: %t, %v", embedded, err)
	}
	// The cash list request started before the bank statement created an embedded cash identity.
	cashSpec, _ := replica.ResourceByName("cash_entries")
	page, err := cashSpec.DecodePage([]byte(`{"itens":[{"id":7,"valor":1.25}],"paginacao":{"limit":100,"offset":0,"total":1}}`), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	write, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer write.Rollback(ctx)
	if err := cashSpec.StorePage(ctx, write, firstReplicaAccount, page, listRevision, 0, false); err != nil {
		t.Fatal(err)
	}
	var pending bool
	if err := write.QueryRow(ctx, `SELECT detail_pending AND amount=1.25 FROM replica.cash_entries WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount).Scan(&pending); err != nil || !pending {
		t.Fatalf("standalone list did not fill the embedded cash identity and queue its detail: %t, %v", pending, err)
	}
	if err := write.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	cashSync := run(firstReplicaAccount, "cash_entries", time.Time{})
	run(secondReplicaAccount, "cash_entries", time.Time{})
	run(secondReplicaAccount, "bank_statements", time.Time{})

	fields := map[string]map[string]string{
		"bank_statements": {"entry_count": "numeric", "date": "date"},
		"cash_entries":    {"type": "text", "amount": "numeric"}, "contacts": {"name": "text"},
		"financial_accounts": {"description": "text"}, "revenue_expense_categories": {"description": "text"},
	}
	for _, name := range []string{"cash_entries", "cash_entry_attachments", "bank_statements", "bank_statement_movements"} {
		spec, ok := replica.ResourceByName(name)
		if !ok || len(spec.Relations) == 0 {
			t.Fatalf("missing relations for %s", name)
		}
		for _, relation := range spec.Relations {
			if err := replica.CheckRelations(ctx, pool, []replica.Relation{{
				SourceTable: name, SourceColumn: relation.Column, TargetTable: relation.Target.Name, TargetFields: fields[relation.Target.Name],
			}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var count int
	err = tx.QueryRow(ctx, `SELECT count(*) FROM replica.bank_statements b
 JOIN replica.bank_statement_movements m ON m.bank_statement_id=b.id
 JOIN replica.cash_entries c ON c.id=m.cash_entry_id
 JOIN replica.cash_entry_attachments a ON a.cash_entry_id=c.id
 WHERE b.olist_id=7 AND b.file='detailed.ofx' AND b.date='2026-11-29'
 AND b.entry_count=1 AND b.reconciled_entry_count=1 AND b.financial_account_id=c.financial_account_id
 AND c.olist_id=7 AND c.history='Detailed cash' AND c.date='2026-11-29' AND c.accrual_date='2026-11-01'
 AND c.amount=12.5001 AND c.type='D' AND EXISTS (SELECT FROM replica.cash_entry_markers mark
  WHERE (mark.account_id,mark.cash_entry_id)=(c.account_id,c.id) AND mark.ordinal=0 AND mark.description='Review' AND mark.deleted_at IS NULL)
 AND m.olist_id=9 AND m.type='C' AND m.status='2' AND m.amount=c.amount
 AND m.contact_id=c.contact_id AND m.revenue_expense_category_id=c.revenue_expense_category_id
 AND a.external AND a.olist_id IS NULL AND a.url='https://example.test/file'`).Scan(&count)
	if err != nil || count != 1 {
		var values string
		_ = tx.QueryRow(ctx, `SELECT jsonb_build_array(b.file,b.date,b.entry_count,b.financial_account_id,c.history,c.date,c.accrual_date,c.type,c.amount,c.markers_present,c.contact_id,c.revenue_expense_category_id,m.type,m.status,m.contact_id,m.revenue_expense_category_id,a.url,a.external)::text
 FROM replica.bank_statements b JOIN replica.bank_statement_movements m ON m.bank_statement_id=b.id
 JOIN replica.cash_entries c ON c.id=m.cash_entry_id JOIN replica.cash_entry_attachments a ON a.cash_entry_id=c.id`).Scan(&values)
		t.Fatalf("typed join returned %d rows, want 1: %v (%s)", count, err, values)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE replica.bank_statement_movements SET cash_entry_id=(SELECT id FROM replica.cash_entries WHERE account_id=$2 AND olist_id=7)
 WHERE account_id=$1 AND olist_id=9`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")

	omit.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		cashSync = run(firstReplicaAccount, "cash_entries", cashSync)
		bankSync = run(firstReplicaAccount, "bank_statements", bankSync)
		for _, table := range []string{"cash_entries", "cash_entry_attachments", "bank_statements", "bank_statement_movements"} {
			var accounts, tombstones, otherTombstones int
			err := pool.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE account_id=$1 AND deleted_at IS NOT NULL),
 count(*) FILTER (WHERE account_id=$2 AND deleted_at IS NOT NULL) FROM replica.`+table, firstReplicaAccount, secondReplicaAccount).Scan(&accounts, &tombstones, &otherTombstones)
			if err != nil || accounts != 2 || tombstones != sweep-1 || otherTombstones != 0 {
				t.Fatalf("%s after sweep %d: rows %d, tombstones %d and %d, error %v", table, sweep, accounts, tombstones, otherTombstones, err)
			}
		}
	}
}
