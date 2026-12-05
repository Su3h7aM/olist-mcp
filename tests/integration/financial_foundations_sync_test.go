//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestFinancialFoundationsSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var omitFinancialAccount atomic.Bool
	var useStagePage atomic.Bool
	page := func(item string) string {
		total := 1
		if item == "" {
			total = 0
		}
		return fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, item, total)
	}
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/contas-financeiras":
			if omitFinancialAccount.Load() && account == firstReplicaAccount {
				body = page("")
			} else {
				body = page(`{"id":7,"descricao":"Main","situacao":"A"}`)
			}
		case "/contas-bancarias":
			body = page(`{"id":7,"descricao":"Checking","banco":{"codigo":"001","descricao":"Example bank"}}`)
		case "/categorias-receita-despesa":
			body = page(`{"id":7,"descricao":"Shipping","grupo":"Fixed expenses"}`)
		case "/intermediadores":
			body = page(`{"id":7,"nome":"Broker"}`)
		case "/intermediadores/7":
			body = `{"id":7,"nome":"Broker","canalVenda":"Store"}`
		case "/usuarios":
			body = page(`{"id":7,"nome":"Example user","emailComunicacao":"notice@example.test","tipo":""}`)
		case "/servicos":
			body = page(`{"id":7,"nome":"Example service","preco":1.1,"situacao":"ATIVO"}`)
		case "/servicos/7":
			body = `{"id":7,"nome":"Example service","preco":12.345,"situacao":"I","codigoListaServicos":"01.01"}`
		case "/info":
			if req.RawQuery != "" {
				return nil, fmt.Errorf("company details query: %q", req.RawQuery)
			}
			body = `{"razaoSocial":"Example company","regimeTributario":1,"enderecoEmpresa":{"cep":"00000-000"}}`
		case "/crm/estagios":
			const stage = `{"id":7,"descricao":"Listed stage","ordem":4}`
			body = "[" + stage + "]"
			if useStagePage.Load() {
				body = page(stage)
			}
		case "/crm/estagios/7":
			body = `{"id":7,"descricao":"Detailed stage","ordem":5}`
		case "/crm/assuntos":
			body = page(`{"id":7,"assunto":"Listed subject","estagio":{"id":7,"descricao":"Embedded stage"},"totalAcoes":2,"proximaAcao":{"tipo":"D","data":"2026-11-30 01:23:45"}}`)
		case "/crm/assuntos/7":
			body = `{"id":7,"assunto":"Detailed subject","cliente":{"id":7,"nome":"Customer","statusCrm":"L"},"estagio":{"id":7,"descricao":"Embedded stage"},"data":"2026-11-29","dataAtualizacao":"2026-11-29 12:00:00","acoesRecentes":{"limit":5,"total":2,"itens":[]}}`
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
		resource := replica.SyncedResource(name)
		kind := replicasync.JobKind(resource)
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
			err := pool.QueryRow(deadline, `SELECT list_observed_at FROM replica_coverage WHERE account_id=$1 AND resource=$2
 AND initial_load_done AND list_observed_at > $3`, account, name, after).Scan(&latest)
			if err == nil {
				waitDetailDrained(t, ctx, pool, account, resource)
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

	stageSync := run(firstReplicaAccount, "crm_stages", time.Time{})
	useStagePage.Store(true)
	run(firstReplicaAccount, "crm_stages", stageSync)
	financialSync := run(firstReplicaAccount, "financial_accounts", time.Time{})
	for _, name := range []string{"bank_accounts", "revenue_expense_categories", "intermediaries", "users", "services", "company_details", "crm_subjects"} {
		run(firstReplicaAccount, name, time.Time{})
	}
	for _, name := range []string{"financial_accounts", "company_details", "crm_subjects"} {
		run(secondReplicaAccount, name, time.Time{})
	}

	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	for _, want := range []struct{ query, value string }{
		{`SELECT status FROM replica.financial_accounts WHERE olist_id=7`, "active"},
		{`SELECT bank_code FROM replica.bank_accounts WHERE olist_id=7`, "001"},
		{`SELECT "group" FROM replica.revenue_expense_categories WHERE olist_id=7`, "Fixed expenses"},
		{`SELECT sales_channel FROM replica.intermediaries WHERE olist_id=7`, "Store"},
		{`SELECT type FROM replica.users WHERE olist_id=7`, "standard_user"},
		{`SELECT price::text FROM replica.services WHERE olist_id=7 AND status='inactive' AND service_list_code='01.01'`, "12.345"},
		{`SELECT tax_regime FROM replica.company_details WHERE olist_id=1 AND address_postal_code='00000-000'`, "simples_nacional"},
		{`SELECT s.description FROM replica.crm_subjects x JOIN replica.crm_stages s ON s.id=x.crm_stage_id
 JOIN replica.contacts c ON c.id=x.contact_id WHERE x.olist_id=7 AND c.olist_id=7 AND c.name='Customer'
 AND x.subject='Detailed subject' AND x.action_count=2 AND x.recent_actions_total=2 AND x.customer_crm_status='lead'
 AND x.next_action_date='2026-11-30' AND x.olist_updated_at='2026-11-29 15:00:00+00'`, "Detailed stage"},
	} {
		var got string
		if err := tx.QueryRow(ctx, want.query).Scan(&got); err != nil || got != want.value {
			t.Errorf("%s: got %q, want %q (%v)", want.query, got, want.value, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE replica.crm_subjects SET crm_stage_id=(SELECT id FROM replica.crm_stages WHERE account_id=$2)
 WHERE account_id=$1`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")

	omitFinancialAccount.Store(true)
	for want := 1; want <= 2; want++ {
		financialSync = run(firstReplicaAccount, "financial_accounts", financialSync)
		var missed, otherMissed int
		var deleted bool
		err := pool.QueryRow(ctx, `SELECT a.missed_scans,a.deleted_at IS NOT NULL,b.missed_scans
 FROM replica.financial_accounts a JOIN replica.financial_accounts b ON a.olist_id=b.olist_id
 WHERE a.account_id=$1 AND b.account_id=$2 AND a.olist_id=7`, firstReplicaAccount, secondReplicaAccount).Scan(&missed, &deleted, &otherMissed)
		if err != nil || missed != want || deleted != (want == 2) || otherMissed != 0 {
			t.Fatalf("sweep %d: missed %d, deleted %t, other account missed %d (%v)", want, missed, deleted, otherMissed, err)
		}
	}
}
