//go:build integration

package integration

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	ordersync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// The dashboard reads what the real order sync writes: coverage, the recorded
// failure and the job pause.
func TestSyncStatusFollowsOrderSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		if _, err := queue.Enqueue(ctx, jobs.Request{Kind: ordersync.JobKind(replica.Orders), AccountID: account, IdempotencyKey: "orders"}); err != nil {
			t.Fatal(err)
		}
	}
	var recovered atomic.Bool
	handlers := ordersync.Handlers(pool, func(_ context.Context, account string, _ olist.Request) (*olist.Response, error) {
		switch {
		case account == firstReplicaAccount:
			return nil, jobs.ErrPauseAccount
		case !recovered.Load():
			return nil, errors.New("fictional upstream failure")
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)}, nil
	})
	config := jobs.DefaultConfig()
	config.PollInterval, config.RetryBase, config.RetryMax, config.MaxAttempts = 5*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond, 1000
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

	status := admin.NewSync(storage.New(pool, nil))
	wait := func(what string, done func(first, second admin.AccountSync) bool) {
		t.Helper()
		var list []admin.AccountSync
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			var err error
			if list, err = status.Status(ctx, time.Now()); err != nil {
				t.Fatal(err)
			}
			// The accounts come in the order of their slugs: first, second.
			if done(list[0], list[1]) {
				return
			}
		}
		t.Fatalf("%s: status = %+v", what, list)
	}

	wait("failures", func(first, second admin.AccountSync) bool {
		a, b := first.Resources[0], second.Resources[0]
		return first.Paused && a.State == admin.SyncIncomplete && a.Failure == admin.SyncAuthorizationRequired &&
			!second.Paused && b.State == admin.SyncIncomplete && b.Failure == admin.SyncFailed
	})
	recovered.Store(true)
	wait("recovery", func(first, second admin.AccountSync) bool {
		b := second.Resources[0]
		return first.Paused && b.State == admin.SyncCurrent && b.Failure == admin.SyncNoFailure && b.LastSync != nil && b.Lag < time.Minute
	})
}
