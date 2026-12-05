//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// A list with pending details is current while the first detail load still
// runs. The detail of a pending row stays absent (D0074). The initial-load flag
// stays false until the detail stage finishes, as on the pilot for 0114.
func TestFirstLoadReadsListWithPendingDetails(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	detailStarted := make(chan struct{})
	// A retry of the detail can call the fetch again, so close the channel once.
	var startOnce sync.Once
	releaseDetail := make(chan struct{})
	handlers := replicasync.Handlers(pool, func(ctx context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/notas":
			if req.RawQuery != "limit=100&offset=0" {
				return nil, fmt.Errorf("unexpected invoice query %q", req.RawQuery)
			}
			body := `{"itens":[{"id":7,"numero":"007","tipo":"S","situacao":6,"dataEmissao":"2026-11-28","dataPrevista":"0000-00-00","valor":23.456,"cliente":{"id":33,"nome":"Customer"},"origem":{"tipo":"venda","id":"800"},"itens":[{"idItem":55,"idProduto":22,"quantidade":1.125}]}],"paginacao":{"limit":100,"offset":0,"total":1}}`
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
		case "/notas/7":
			startOnce.Do(func() { close(detailStarted) })
			select {
			case <-releaseDetail:
				return &olist.Response{Status: http.StatusServiceUnavailable}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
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
		close(releaseDetail)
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
	select {
	case <-detailStarted:
	case <-deadline.Done():
		t.Fatal("invoice detail load did not start")
	}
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
	resource := replica.SyncedResource("invoices")
	if !listFreshAt(t, pool, firstReplicaAccount, resource, time.Now()) {
		t.Fatal("the first invoice list is not current")
	}
	if ids := replicaListIDs(t, pool, firstReplicaAccount, resource, 100, 0); !slices.Equal(ids, []int64{7}) {
		t.Fatalf("invoice list rows = %v", ids)
	}
	// The list fields are stored. The detail is not, so nothing can answer it.
	var number string
	var noDetail bool
	if err := pool.QueryRow(ctx, `SELECT number, detail IS NULL FROM replica.invoices
 WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount).Scan(&number, &noDetail); err != nil || number != "007" || !noDetail {
		t.Fatalf("pending invoice = %q, no detail = %t, %v", number, noDetail, err)
	}
	// 0114 pilot state: the list observation ages out while the first
	// detail load still runs. The list is then not current either (P0114-1).
	if _, err := pool.Exec(ctx, `UPDATE replica_coverage SET list_observed_at = statement_timestamp() - $2::interval
 WHERE account_id=$1 AND resource='invoices'`, firstReplicaAccount, resource.Cadence.Fresh+time.Minute); err != nil {
		t.Fatal(err)
	}
	if listFreshAt(t, pool, firstReplicaAccount, resource, time.Now()) {
		t.Fatal("an aged list observation is still current")
	}
}
