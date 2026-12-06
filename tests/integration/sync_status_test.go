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
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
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

func TestForbiddenListBackoffAndRecovery(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	if _, err := pool.Exec(ctx, `UPDATE accounts SET status='active' WHERE id=$1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	queue := jobs.NewQueue(pool)
	kind := ordersync.JobKind(replica.Orders)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	var recovered atomic.Bool
	handlers := ordersync.Handlers(pool, func(_ context.Context, _ string, _ olist.Request) (*olist.Response, error) {
		if !recovered.Load() {
			return &olist.Response{Status: http.StatusForbidden}, nil
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)}, nil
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
	status := admin.NewSync(storage.New(pool, nil))
	deadline := time.Now().Add(5 * time.Second)
	var state, reason, coverage string
	var next time.Time
	var attempts int
	for time.Now().Before(deadline) {
		err = pool.QueryRow(ctx, `SELECT j.state,j.attempts,j.next_run_at,j.last_error,COALESCE(c.last_error,'') FROM jobs j LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$3 WHERE j.kind=$1 AND j.account_id=$2`, kind, firstReplicaAccount, replica.Orders.Name).Scan(&state, &attempts, &next, &reason, &coverage)
		if err == nil && reason != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	want := telemetry.CauseText(jobs.ErrResourceUnavailable)
	if err != nil || state != "pending" || attempts != 1 || time.Until(next) < jobs.ResourceProbeInterval-time.Minute || time.Until(next) > jobs.ResourceProbeInterval || reason != want || coverage != want {
		t.Fatalf("state=%s attempts=%d next=%v reason=%q coverage=%q error=%v", state, attempts, next, reason, coverage, err)
	}
	if err := ordersync.TickSchedule(ctx, queue, firstReplicaAccount, []string{kind}, time.Now()); err != nil {
		t.Fatal(err)
	}
	var scheduled time.Time
	if err := pool.QueryRow(ctx, `SELECT next_run_at FROM jobs WHERE kind=$1 AND account_id=$2`, kind, firstReplicaAccount).Scan(&scheduled); err != nil || !scheduled.Equal(next) {
		t.Fatalf("tick changed backoff: %v %v", scheduled, err)
	}
	accounts, err := status.Status(ctx, time.Now())
	if err != nil || accounts[0].Resources[0].Failure != admin.SyncUnavailable {
		t.Fatalf("status = %+v, error = %v", accounts, err)
	}
	recovered.Store(true)
	if err := status.RetryUnavailableResource(ctx, admin.Actor{}, "first", replica.Orders.Name); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) {
		accounts, err = status.Status(ctx, time.Now())
		if err == nil && accounts[0].Resources[0].Failure == admin.SyncNoFailure && accounts[0].Resources[0].LastSync != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("recovery status = %+v, error = %v", accounts, err)
}
