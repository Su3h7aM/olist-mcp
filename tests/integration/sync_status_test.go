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
	var recovered bool
	handlers := ordersync.Handlers(pool, func(_ context.Context, account string, _ olist.Request) (*olist.Response, error) {
		switch {
		case account == firstReplicaAccount:
			return nil, jobs.ErrPauseAccount
		case !recovered:
			return nil, errors.New("fictional upstream failure")
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)}, nil
	})
	kind := ordersync.JobKind(replica.Orders)
	list := map[string]jobs.Handler{kind: handlers[kind]}
	driveMap(t, ctx, queue, list, 4, nil)
	status := admin.NewSync(storage.New(pool, nil))
	read := func() (admin.AccountSync, admin.AccountSync) {
		t.Helper()
		accounts, err := status.Status(ctx, time.Now())
		if err != nil || len(accounts) != 2 {
			t.Fatalf("sync status = %+v, %v", accounts, err)
		}
		return accounts[0], accounts[1]
	}
	first, second := read()
	a, b := first.Resources[0], second.Resources[0]
	if !first.Paused || a.State != admin.SyncIncomplete || a.Failure != admin.SyncAuthorizationRequired ||
		second.Paused || b.State != admin.SyncIncomplete || b.Failure != admin.SyncFailed {
		t.Fatalf("failure status = %+v, %+v", first, second)
	}
	recovered = true
	runBackoffSteps(t, pool, handlers, kind, 1)
	first, second = read()
	b = second.Resources[0]
	if !first.Paused || b.State != admin.SyncCurrent || b.Failure != admin.SyncNoFailure || b.LastSync == nil || b.Lag >= time.Minute {
		t.Fatalf("recovery status = %+v, %+v", first, second)
	}
}
