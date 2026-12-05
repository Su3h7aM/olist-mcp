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

// TestCRMDetailSync covers parity group O: the actions and the annotations of a
// CRM subject. Both list routes name the subject, so the sync sweeps the
// subjects of the account, one page per step.
func TestCRMDetailSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var withoutActions atomic.Bool

	page := func(items string, total int) string {
		return fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, items, total)
	}
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		query, _ := url.ParseQuery(req.RawQuery)
		var body string
		switch req.Path {
		case "/crm/assuntos":
			body = page(`{"id":42,"assunto":"Renewal","totalAcoes":2},{"id":43,"assunto":"Onboarding"}`, 2)
		case "/crm/assuntos/42":
			body = `{"id":42,"assunto":"Renewal","data":"2026-11-20","dataAtualizacao":"2026-11-20 10:00:00"}`
		case "/crm/assuntos/43":
			body = `{"id":43,"assunto":"Onboarding","data":"2026-11-21"}`
		case "/crm/assuntos/42/acoes", "/crm/assuntos/43/acoes":
			if query.Get("limit") != "100" || query.Get("offset") != "0" {
				return nil, fmt.Errorf("%s page query %q", req.Path, req.RawQuery)
			}
			if req.Path == "/crm/assuntos/43/acoes" || withoutActions.Load() {
				body = page("", 0)
				break
			}
			created := "2026-11-20 08:00:00"
			if account == secondReplicaAccount {
				created = "2026-11-20 09:00:00"
			}
			body = page(fmt.Sprintf(`{"id":100,"descricao":"Call the customer","dataCriacao":"%s","tipoData":"D","data":"2026-12-01 09:30:00","idUsuario":{"id":5,"nome":"Owner"},"idUsuarioResponsavel":{"id":6,"nome":"Owner two"},"acaoConcluida":true,"dataConcluida":"2026-11-25"},{"id":101,"descricao":"Send the contract","tipoData":"N"}`, created), 2)
		case "/crm/assuntos/42/acoes/100":
			created := "2026-11-20 08:00:00"
			if account == secondReplicaAccount {
				created = "2026-11-20 09:00:00"
			}
			body = fmt.Sprintf(`{"id":100,"idContato":7,"idAssunto":42,"descricao":"Call the customer","tipoData":"D","data":"2026-12-01 09:30:00","acaoConcluida":true,"dataConcluida":"2026-11-25","dataCriacao":"%s"}`, created)
		case "/crm/assuntos/42/acoes/101":
			body = `{"id":101,"idAssunto":42,"descricao":"Send the contract","tipoData":"N"}`
		case "/crm/assuntos/42/anotacoes", "/crm/assuntos/43/anotacoes":
			if req.Path == "/crm/assuntos/43/anotacoes" {
				body = page("", 0)
				break
			}
			body = page(`{"id":200,"data":"2026-11-22","anotacao":"Customer asked for a discount","usuario":{"id":5,"nome":"Owner"}}`, 1)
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
			err := pool.QueryRow(deadline, `SELECT list_observed_at FROM replica_coverage WHERE account_id=$1 AND resource=$2
 AND initial_load_done AND list_observed_at > $3`, account, name, after).Scan(&latest)
			if err == nil {
				waitDetailDrained(t, ctx, pool, account, replica.SyncedResource(name))
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state, lastError string
		var checkpoint []byte
		_ = pool.QueryRow(ctx, `SELECT state,checkpoint FROM jobs WHERE id=$1`, id).Scan(&state, &checkpoint)
		_ = pool.QueryRow(ctx, `SELECT COALESCE(last_error,'') FROM replica_coverage WHERE account_id=$1 AND resource=$2`, account, name).Scan(&lastError)
		t.Fatalf("%s sync did not finish: state %s, checkpoint %s, error %s", kind, state, checkpoint, lastError)
		return time.Time{}
	}

	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		run(account, "crm_subjects", time.Time{})
		run(account, "crm_actions", time.Time{})
		run(account, "crm_annotations", time.Time{})
	}

	record := replicasync.NewReadThrough(pool)
	revision, err := record.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := record.Record(ctx, firstReplicaAccount, replica.ListCRMMarkers, 42, revision, nil, []byte(`[{"descricao":"Hot lead","cor":"#CC0000"}]`)); err != nil {
		t.Fatal(err)
	}

	read := func(account string, queries map[string]string) {
		t.Helper()
		tx, err := replica.BeginRead(ctx, pool, []string{account})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		for query, want := range queries {
			var got string
			if err := tx.QueryRow(ctx, query).Scan(&got); err != nil || got != want {
				t.Errorf("%s: %s = %q, want %q (%v)", account, query, got, want, err)
			}
		}
	}
	read(firstReplicaAccount, map[string]string{
		`SELECT count(*)::text FROM replica.crm_actions`:                            "2",
		`SELECT description FROM replica.crm_actions WHERE olist_id=100`:            "Call the customer",
		`SELECT action_completed::text FROM replica.crm_actions WHERE olist_id=100`: "true",
		`SELECT date_type FROM replica.crm_actions WHERE olist_id=100`:              "D",
		`SELECT date_type FROM replica.crm_actions WHERE olist_id=101`:              "N",
		`SELECT occurred_at::text FROM replica.crm_actions WHERE olist_id=100`:      "2026-12-01 12:30:00+00",
		`SELECT created_at::text FROM replica.crm_actions WHERE olist_id=100`:       "2026-11-20 11:00:00+00",
		`SELECT completed_at::text FROM replica.crm_actions WHERE olist_id=100`:     "2026-11-25 03:00:00+00",
		`SELECT detail_pending::text FROM replica.crm_actions WHERE olist_id=100`:   "false",
		`SELECT c.olist_id::text FROM replica.crm_actions a JOIN replica.contacts c ON c.id=a.contact_id
  WHERE a.olist_id=100`: "7",
		`SELECT u.olist_id::text FROM replica.crm_actions a JOIN replica.users u ON u.id=a.user_id WHERE a.olist_id=100`:             "5",
		`SELECT u.olist_id::text FROM replica.crm_actions a JOIN replica.users u ON u.id=a.responsible_user_id WHERE a.olist_id=100`: "6",
		`SELECT s.olist_id::text FROM replica.crm_actions a JOIN replica.crm_subjects s ON s.id=a.crm_subject_id
  WHERE a.olist_id=100`: "42",
		`SELECT detail->>'idAssunto' FROM replica.crm_actions WHERE olist_id=100`:  "42",
		`SELECT annotation FROM replica.crm_annotations WHERE olist_id=200`:        "Customer asked for a discount",
		`SELECT occurred_at::text FROM replica.crm_annotations WHERE olist_id=200`: "2026-11-22 03:00:00+00",
		`SELECT s.olist_id::text FROM replica.crm_annotations a JOIN replica.crm_subjects s ON s.id=a.crm_subject_id
  WHERE a.olist_id=200`: "42",
		`SELECT m.description||':'||m.color FROM replica.crm_subject_markers m JOIN replica.crm_subjects s
 ON (m.account_id,m.crm_subject_id)=(s.account_id,s.id) WHERE s.olist_id=42 AND m.deleted_at IS NULL`: "Hot lead:#CC0000",
	})
	read(secondReplicaAccount, map[string]string{
		`SELECT count(*)::text FROM replica.crm_actions`:                          "2",
		`SELECT created_at::text FROM replica.crm_actions WHERE olist_id=100`:     "2026-11-20 12:00:00+00",
		`SELECT detail_pending::text FROM replica.crm_actions WHERE olist_id=100`: "false",
	})

	for _, spec := range []struct {
		table  string
		column string
		target string
		fields map[string]string
	}{
		{"crm_actions", "crm_subject_id", "crm_subjects", map[string]string{"id": "bigint", "account_id": "uuid", "subject": "text"}},
		{"crm_actions", "contact_id", "contacts", map[string]string{"id": "bigint", "account_id": "uuid", "name": "text", "code": "text", "tax_id": "text", "status": "text", "person_type": "text", "email": "text", "phone": "text"}},
		{"crm_actions", "user_id", "users", map[string]string{"id": "bigint", "account_id": "uuid", "name": "text"}},
		{"crm_actions", "responsible_user_id", "users", map[string]string{"id": "bigint", "account_id": "uuid", "name": "text"}},
		{"crm_annotations", "crm_subject_id", "crm_subjects", map[string]string{"id": "bigint", "account_id": "uuid", "subject": "text"}},
	} {
		relation := replica.Relation{SourceTable: spec.table, SourceColumn: spec.column, TargetTable: spec.target, TargetFields: spec.fields}
		if err := replica.CheckRelations(ctx, pool, []replica.Relation{relation}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = pool.Exec(ctx, `UPDATE replica.crm_actions SET crm_subject_id=(
  SELECT id FROM replica.crm_subjects WHERE account_id=$2 ORDER BY olist_id LIMIT 1)
  WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")

	assertMissing := func(missed int, deleted bool) {
		t.Helper()
		var gotMissed int
		var gotDeleted bool
		err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.crm_actions
  WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount).Scan(&gotMissed, &gotDeleted)
		if err != nil || gotMissed != missed || gotDeleted != deleted {
			t.Fatalf("missing CRM action: missed=%d deleted=%t, want missed=%d deleted=%t: %v", gotMissed, gotDeleted, missed, deleted, err)
		}
	}
	latest := run(firstReplicaAccount, "crm_actions", time.Time{})
	withoutActions.Store(true)
	latest = run(firstReplicaAccount, "crm_actions", latest)
	assertMissing(1, false)
	run(firstReplicaAccount, "crm_actions", latest)
	assertMissing(2, true)
}
