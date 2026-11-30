//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// A complete list with pending details answers list-only reads while the
// first detail load still runs. Detail-only fields of pending rows stay
// not ready (D0074). The initial-load flag stays false until the detail
// stage finishes, as on the pilot for 0114.
func TestFirstLoadListOnlyReadAnswers(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/notas":
			if req.RawQuery != "limit=100&offset=0" {
				return nil, fmt.Errorf("unexpected invoice query %q", req.RawQuery)
			}
			body := `{"itens":[{"id":7,"numero":"007","tipo":"S","situacao":6,"dataEmissao":"2026-11-28","dataPrevista":"0000-00-00","valor":23.456,"cliente":{"id":33,"nome":"Customer"},"origem":{"tipo":"venda","id":"800"},"itens":[{"idItem":55,"idProduto":22,"quantidade":1.125}]}],"paginacao":{"limit":100,"offset":0,"total":1}}`
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
		case "/notas/7":
			// The detail never loads: the first detail load keeps running.
			return &olist.Response{Status: http.StatusServiceUnavailable}, nil
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(jobs.NewQueue(pool), config, handlers)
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
	kind := replicasync.JobKind(replica.SyncedResource("invoices"))
	if _, err := jobs.NewQueue(pool).Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		var observed time.Time
		var done bool
		if err := pool.QueryRow(deadline, `SELECT list_observed_at, initial_load_done FROM replica_coverage
 WHERE account_id=$1 AND resource='invoices'`, firstReplicaAccount).Scan(&observed, &done); err == nil && !observed.IsZero() {
			if done {
				t.Fatal("initial load finished while the detail never loads")
			}
			break
		}
		if deadline.Err() != nil {
			t.Fatal("invoice list did not complete while the detail load runs")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var pending int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.invoices
 WHERE account_id=$1 AND detail_pending AND deleted_at IS NULL`, firstReplicaAccount).Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("pending invoice details = %d, err = %v", pending, err)
	}
	reader, err := query.NewTypedReader(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	credential := &policy.Credential{ID: "reader", Accounts: map[string]map[catalog.Scope]policy.Grant{
		"first": {catalog.ParseScope("invoices:read"): nil},
	}}
	read := func(fields string) (query.ReadPage, error) {
		return reader.Read(ctx, credential, json.RawMessage(`{"entity":"invoices","accounts":["first"],"fields":[`+fields+`]}`), query.ReadActions{
			Resolve: func(context.Context, string) (string, error) { return firstReplicaAccount, nil },
			Demand: func(ctx context.Context, account string, resource replica.Resource) (time.Duration, error) {
				return replicasync.RequestList(ctx, pool, account, resource, time.Now)
			},
		})
	}
	page, err := read(`"id"`)
	if err != nil || len(page.Rows) != 1 {
		t.Fatalf("list-only read = %+v, err = %v", page, err)
	}
	var row struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil || row.ID != 7 {
		t.Fatalf("list-only row = %s, err = %v", page.Rows[0].Data, err)
	}
	if _, err := read(`"id","notes"`); query.PublicReadError(err).Code != "data_not_ready" {
		t.Fatalf("detail-only field read = %v, want data_not_ready", err)
	}
	// 0114 pilot state: the list observation ages out while the first
	// detail load still runs. A list-only read then waits too (P0114-1).
	if _, err := pool.Exec(ctx, `UPDATE replica_coverage SET list_observed_at = statement_timestamp() - interval '8 hours'
 WHERE account_id=$1 AND resource='invoices'`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := read(`"id"`); query.PublicReadError(err).Code != "data_not_ready" {
		t.Fatalf("stale-list read = %v, want data_not_ready", err)
	}
}
