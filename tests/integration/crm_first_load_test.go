//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestCRMFirstLoadWaitsForSubjects(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/crm/assuntos":
			body = `{"itens":[{"id":42,"assunto":"Renewal"}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		case "/crm/assuntos/42":
			body = `{"id":42,"assunto":"Renewal","data":"2026-11-20"}`
		case "/crm/assuntos/42/acoes":
			body = `{"itens":[{"id":101,"descricao":"Send","tipoData":"N"}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		case "/crm/assuntos/42/acoes/101":
			body = `{"id":101,"idAssunto":42,"descricao":"Send","tipoData":"N"}`
		case "/crm/assuntos/42/anotacoes":
			body = `{"itens":[{"id":200,"anotacao":"x"}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	kinds := []string{"sync-crm_actions", "sync-crm_annotations", "sync-crm_subjects"}
	if err := replicasync.TickSchedule(ctx, queue, firstReplicaAccount, kinds, time.Now()); err != nil {
		t.Fatal(err)
	}
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	defer func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	}()
	deadline, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	for {
		var subjects, walks int
		err := pool.QueryRow(deadline, `SELECT count(*) FILTER (WHERE resource='crm_subjects' AND list_observed_at IS NOT NULL), count(*) FILTER (WHERE resource IN ('crm_actions','crm_annotations') AND list_observed_at IS NOT NULL) FROM replica_coverage WHERE account_id=$1`, firstReplicaAccount).Scan(&subjects, &walks)
		if err != nil {
			t.Fatal(err)
		}
		if walks > 0 && subjects == 0 {
			t.Fatal("walk published before subjects")
		}
		if subjects == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE account_id=$1 AND kind IN ('sync-crm_actions','sync-crm_annotations') AND checkpoint->>'Stage'=''`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	for {
		var walks int
		if err := pool.QueryRow(deadline, `SELECT count(*) FROM replica_coverage WHERE account_id=$1 AND resource IN ('crm_actions','crm_annotations') AND list_observed_at IS NOT NULL`, firstReplicaAccount).Scan(&walks); err != nil {
			t.Fatal(err)
		}
		if walks == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, table := range []string{"crm_subjects", "crm_actions", "crm_annotations"} {
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.`+table+` WHERE account_id=$1`, firstReplicaAccount).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s rows = %d: %v", table, count, err)
		}
	}
}

// A child page with rows wakes the detail job, so a pending child does not wait
// for the whole walk to complete.
func TestCRMWalkPageWakesDetailJob(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/crm/assuntos":
			body = `{"itens":[{"id":42,"assunto":"Renewal"},{"id":43,"assunto":"Upgrade"}],"paginacao":{"limit":100,"offset":0,"total":2}}`
		case "/crm/assuntos/42/acoes":
			body = `{"itens":[{"id":101,"descricao":"Send","tipoData":"N"}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	walk := replica.SyncedResource("crm_actions")
	subjects, actions, detail := replicasync.JobKind(replica.SyncedResource("crm_subjects")), replicasync.JobKind(walk), replicasync.DetailJobKind(walk)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: subjects, AccountID: firstReplicaAccount, IdempotencyKey: subjects}); err != nil {
		t.Fatal(err)
	}
	// The start and the list page that publishes.
	driveMap(t, ctx, queue, map[string]jobs.Handler{subjects: handlers[subjects]}, 2, nil)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: detail, AccountID: firstReplicaAccount, IdempotencyKey: detail, NextRun: time.Now().Add(24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: actions, AccountID: firstReplicaAccount, IdempotencyKey: actions}); err != nil {
		t.Fatal(err)
	}
	// The start, the choice of subject 42 and its one page. Subject 43 is
	// still to walk.
	driveMap(t, ctx, queue, map[string]jobs.Handler{actions: handlers[actions]}, 3, nil)
	var stage string
	var woken bool
	if err := pool.QueryRow(ctx, `SELECT (SELECT checkpoint->>'Stage' FROM jobs WHERE account_id=$1 AND kind=$2),
 (SELECT next_run_at<=statement_timestamp() FROM jobs WHERE account_id=$1 AND kind=$3)`, firstReplicaAccount, actions, detail).Scan(&stage, &woken); err != nil {
		t.Fatal(err)
	}
	if stage != replicasync.StageChildren || !woken {
		t.Fatalf("walk stage %q, detail job woken %t", stage, woken)
	}
}
