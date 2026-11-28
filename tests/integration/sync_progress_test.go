//go:build integration

package integration

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// TestSyncStatusProgress reads a load that stops in its detail stage: one of
// three orders loaded, the next detail failing.
func TestSyncStatusProgress(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	// Only a running account has an estimate.
	if _, err := pool.Exec(ctx, `UPDATE accounts SET status='active' WHERE id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	queue := jobs.NewQueue(pool)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: replicasync.OrdersJob, AccountID: firstReplicaAccount, IdempotencyKey: replicasync.JobKind(replica.Orders)}); err != nil {
		t.Fatal(err)
	}
	service := replicasync.NewOrders(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/pedidos":
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[{"id":1,"numeroPedido":1},{"id":2,"numeroPedido":2},{"id":3,"numeroPedido":3}],"paginacao":{"limit":100,"offset":0,"total":3}}`)}, nil
		case "/pedidos/3":
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":3,"numeroPedido":3,"itens":[]}`)}, nil
		}
		return nil, errors.New("fake detail failure")
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, map[string]jobs.Handler{replicasync.OrdersJob: service.Run})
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

	status := admin.NewSync(storage.New(pool, nil))
	// Two minutes from now, so that the cycle is old enough for an estimate.
	later := time.Now().Add(2 * time.Minute)
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, err := status.Status(ctx, later)
		if err != nil {
			t.Fatal(err)
		}
		var orders admin.ResourceSync
		for _, account := range list {
			if account.Account.ID == firstReplicaAccount {
				orders = account.Resources[0]
			}
		}
		if orders.Failure == admin.SyncFailed && orders.Load != nil && orders.Load.Done == 1 {
			// The window is the age of the cycle, so the one loaded record is in
			// it: two records are left at one in about two minutes.
			if orders.Records != 3 || orders.OlistTotal == nil || *orders.OlistTotal != 3 || orders.Load.Stage != admin.LoadDetails || orders.Load.Of != 3 ||
				orders.Load.Left < 3*time.Minute || orders.Load.Left > 5*time.Minute {
				t.Fatalf("orders = %+v, load %+v", orders, *orders.Load)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no progress: %+v", orders)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
