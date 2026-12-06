//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestSyncPendingDetailsResumeNewestFirst(t *testing.T) {
	pool := newOrderReplicaPool(t)
	queue := jobs.NewQueue(pool)
	kind := replicasync.JobKind(replica.Orders)
	detailKind := replicasync.DetailJobKind(replica.Orders)
	ctx := t.Context()
	id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	var failed bool
	fetch := func(_ context.Context, _ string, req olist.Request) (*olist.Response, proxy.Report, error) {
		paths = append(paths, req.Path)
		report := proxy.Report{Attempts: 1}
		if req.Path == "/pedidos" {
			body := `{"itens":[{"id":99,"numeroPedido":99,"situacao":3,"dataCriacao":"2026-11-10"},{"id":10,"numeroPedido":10,"situacao":2,"dataCriacao":"2026-11-20"},{"id":1000,"numeroPedido":1000,"situacao":2},{"id":20,"numeroPedido":20,"situacao":2,"dataCriacao":"2026-11-20"}],"paginacao":{"limit":100,"offset":0,"total":4}}`
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, report, nil
		}
		if req.Path == "/pedidos/20" && !failed {
			failed = true
			return &olist.Response{Status: http.StatusInternalServerError}, proxy.Report{Attempts: 2, RateLimited: 1, BudgetWait: 250 * time.Millisecond}, nil
		}
		return &olist.Response{Status: http.StatusOK, Body: fmt.Appendf(nil, `{"id":%s,"numeroPedido":11}`, strings.TrimPrefix(req.Path, "/pedidos/"))}, report, nil
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	runLeases := func(kind string, count int) {
		t.Helper()
		runCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		handler := replicasync.Handlers(pool, fetch, replicasync.Options{Logger: logger})[kind]
		config := jobs.DefaultConfig()
		config.PollInterval, config.RetryBase = 5*time.Millisecond, time.Millisecond
		config.OnFailure = func(_ jobs.Job, err error) {
			logger.LogAttrs(ctx, slog.LevelError, "replica sync job failed", replicasync.JobFailureFields(err)...)
		}
		runner, err := jobs.NewRunner(queue, config, map[string]jobs.Handler{kind: func(ctx context.Context, work *jobs.Work) error {
			err := handler(ctx, work)
			count--
			if count == 0 {
				stop()
			}
			return err
		}})
		if err != nil {
			t.Fatal(err)
		}
		if err := runner.Run(runCtx); err != nil || count != 0 {
			t.Fatalf("runner stopped with %d leases left: %v", count, err)
		}
	}
	runLeases(kind, 2) // Start, list. The list ensures the detail job.
	var checkpoint replicasync.Checkpoint
	var body []byte
	if err := pool.QueryRow(ctx, "SELECT checkpoint FROM jobs WHERE id=$1", id).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &checkpoint); err != nil {
		t.Fatal(err)
	}
	if checkpoint.Stage != "" || checkpoint.Total != 4 || checkpoint.Sweep == 0 {
		t.Fatalf("unexpected list checkpoint after two leases: %+v\n%s", checkpoint, logs.String())
	}
	runLeases(detailKind, 2) // Failed detail, then the next newest one.
	var pending int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM replica.orders WHERE account_id=$1 AND detail_pending", firstReplicaAccount).Scan(&pending); err != nil || pending != 3 {
		t.Fatalf("pending after the failure = %d, err = %v", pending, err)
	}
	runLeases(detailKind, 3) // Two other details and the drain.
	expireRowBackoff(t, pool, detailKind)
	runLeases(detailKind, 2) // The failed detail again, and the drain.
	want := []string{"/pedidos", "/pedidos/20", "/pedidos/10", "/pedidos/99", "/pedidos/1000", "/pedidos/20"}
	if !slices.Equal(paths, want) {
		t.Errorf("sync paths = %v, want %v", paths, want)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM replica.orders WHERE account_id=$1 AND detail_pending", firstReplicaAccount).Scan(&pending); err != nil || pending != 0 {
		t.Fatalf("pending after restart = %d: %v", pending, err)
	}
	decoder := json.NewDecoder(&logs)
	var cycleLogs, failedLogs, jobLogs, drainedLogs int
	for {
		var line map[string]any
		if err := decoder.Decode(&line); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if _, present := line["record_id"]; present {
			t.Error("sync log contains a record ID")
		}
		switch line["msg"] {
		case "replica sync cycle completed":
			cycleLogs++
			assertSyncCallFields(t, line, 1, 0, 0)
		case "replica sync job failed":
			failedLogs++
			assertSyncCallFields(t, line, 2, 1, 250)
		case "replica sync job completed":
			jobLogs++
			calls := float64(1)
			// The list start and the two drains make no call.
			if jobLogs == 1 || jobLogs == 6 || jobLogs == 8 {
				calls = 0
			}
			assertSyncCallFields(t, line, calls, 0, 0)
		case "replica sync details drained":
			drainedLogs++
		}
	}
	if cycleLogs != 1 || failedLogs != 1 || jobLogs != 8 || drainedLogs != 2 {
		t.Errorf("logs = %d cycle, %d failure, %d completed job, %d drained; want 1, 1, 8, 2", cycleLogs, failedLogs, jobLogs, drainedLogs)
	}
}

func assertSyncCallFields(t *testing.T, line map[string]any, calls, limited, waitMS float64) {
	t.Helper()
	for key, want := range map[string]float64{"olist_calls": calls, "olist_429s": limited, "rate_limit_wait_ms": waitMS} {
		if got := line[key]; got != want {
			t.Errorf("%s %s = %v, want %v", line["msg"], key, got, want)
		}
	}
}
