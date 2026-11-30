//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

type windowFetch = func(context.Context, string, olist.Request) (*olist.Response, error)

func startWindowRunner(t *testing.T, pool *pgxpool.Pool, resource replica.Resource, fetch windowFetch, onFailure func(jobs.Job, error)) func() {
	t.Helper()
	kind := replicasync.JobKind(resource) + "-windows"
	config := jobs.DefaultConfig()
	config.PollInterval = 10 * time.Millisecond
	config.OnFailure = onFailure
	runner, err := jobs.NewRunner(jobs.NewQueue(pool), config, map[string]jobs.Handler{kind: replicasync.Handlers(pool, fetch)[kind]})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- runner.Run(ctx) }()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(stop)
	return stop
}

func waitWindow(t *testing.T, pool *pgxpool.Pool, r replica.Resource, w replica.Window) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica_window_coverage WHERE `+replica.WindowKeySQL+` AND generation IS NOT NULL)`, w.Key(firstReplicaAccount, r)...).Scan(&ok); err == nil && ok {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("window did not publish: %s/%s %s", r.Name, w.DateField, w.Start.Format(time.DateOnly))
}

func replyWindow(t *testing.T, offset, total int, rows []json.RawMessage) (*olist.Response, error) {
	t.Helper()
	if rows == nil {
		rows = []json.RawMessage{}
	}
	body, err := json.Marshal(map[string]any{"itens": rows, "paginacao": map[string]int{"limit": replicasync.PageSize, "offset": offset, "total": total}})
	return &olist.Response{Status: http.StatusOK, Body: body}, err
}

func TestWindowSyncResumeAndBackfill(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	now := time.Now()
	month := replica.MonthWindow("created_at", now)
	prev := replica.Window{DateField: month.DateField, Start: month.Start.AddDate(0, -1, 0), End: month.Start}
	oldest := prev.Start.AddDate(0, -1, 0).Format(time.DateOnly)
	kind := replicasync.JobKind(replica.Orders) + "-windows"
	if _, err := pool.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_revision) VALUES ($1,'orders',1)`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.orders (account_id,olist_id,created_at,list_item,raw,revision,list_revision,scan_revision)
  VALUES ($1,999,$2::date,jsonb_build_object('dataCriacao',$2::date::text),'{}',1,1,1)`, firstReplicaAccount, oldest); err != nil {
		t.Fatal(err)
	}
	if err := replicasync.TickSchedule(ctx, jobs.NewQueue(pool), firstReplicaAccount, []string{kind}, now); err != nil {
		t.Fatal(err)
	}
	calls := make(chan string, 32)
	failed := make(chan error, 4)
	fetch := func(fail bool) windowFetch {
		return func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
			params, err := url.ParseQuery(req.RawQuery)
			if err != nil {
				return nil, err
			}
			day := params.Get("dataInicial")
			offset, _ := strconv.Atoi(params.Get("offset"))
			calls <- fmt.Sprintf("%s/%d", day, offset)
			if day != month.Start.Format(time.DateOnly) {
				return replyWindow(t, offset, 0, nil)
			}
			if params.Get("dataFinal") != month.End.AddDate(0, 0, -1).Format(time.DateOnly) || params.Has("dataAtualizacao") {
				return nil, fmt.Errorf("incorrect window request")
			}
			if offset != 0 && fail {
				return &olist.Response{Status: http.StatusServiceUnavailable}, nil
			}
			total := replicasync.PageSize + 1
			rows := make([]json.RawMessage, 0, replicasync.PageSize)
			for i := offset; i < min(total, offset+replicasync.PageSize); i++ {
				rows = append(rows, fmt.Appendf(nil, `{"id":%d,"numeroPedido":%d,"dataCriacao":%q}`, i+1, i+1, day))
			}
			return replyWindow(t, offset, total, rows)
		}
	}
	stop := startWindowRunner(t, pool, replica.Orders, fetch(true), func(_ jobs.Job, err error) { failed <- err })
	select {
	case <-failed:
	case <-time.After(4 * time.Second):
		t.Fatal("second page failure did not reach the runner")
	}
	stop()
	var seen, proofs int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM replica_window_seen),(SELECT count(*) FROM replica_window_coverage WHERE generation IS NOT NULL)`).Scan(&seen, &proofs); err != nil || seen != replicasync.PageSize || proofs != 0 {
		t.Fatalf("failed page: seen=%d proofs=%d: %v", seen, proofs, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE kind=$1`, kind); err != nil {
		t.Fatal(err)
	}
	stop = startWindowRunner(t, pool, replica.Orders, fetch(false), func(_ jobs.Job, err error) { t.Log(err) })
	waitWindow(t, pool, replica.Orders, month)
	waitWindow(t, pool, replica.Orders, prev)
	stop()
	close(calls)
	jan := month.Start.Format(time.DateOnly)
	want := []string{jan + "/0", jan + "/100", jan + "/100", prev.Start.Format(time.DateOnly) + "/0"}
	var got []string
	for call := range calls {
		got = append(got, call)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("list calls %v, want %v", got, want)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica_window_members WHERE window_start=$1 AND misses=0`, month.Start).Scan(&count); err != nil || count != 101 {
		t.Fatalf("tied rows: count=%d: %v", count, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica_window_members WHERE window_start=$1`, prev.Start).Scan(&count); err != nil || count != 0 {
		t.Fatalf("empty prior month: count=%d: %v", count, err)
	}
}

func TestWindowSyncPartitionUnionAndDemand(t *testing.T) {
	pool := newOrderReplicaPool(t)
	resource := replica.ServiceOrders
	month := replica.MonthWindow("date", time.Now())
	future := replica.Window{DateField: month.DateField, Start: month.End, End: month.End.AddDate(0, 1, 0)}
	if _, err := replicasync.RequestWindows(t.Context(), pool, firstReplicaAccount, resource, []replica.Window{future, future}, time.Now); err != nil {
		t.Fatal(err)
	}
	calls := make(chan string, 32)
	fetch := func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		params, err := url.ParseQuery(req.RawQuery)
		if err != nil {
			return nil, err
		}
		day, partition := params.Get("dataInicialEmissao"), params.Get("situacao")
		calls <- day + "/" + partition
		if (partition == "0" || partition == "3") && day == month.Start.Format(time.DateOnly) {
			return replyWindow(t, 0, 1, []json.RawMessage{fmt.Appendf(nil, `{"id":1,"situacao":3,"data":%q}`, day)})
		}
		return replyWindow(t, 0, 0, nil)
	}
	stop := startWindowRunner(t, pool, resource, fetch, func(_ jobs.Job, err error) { t.Log(err) })
	waitWindow(t, pool, resource, month)
	waitWindow(t, pool, resource, future)
	stop()
	close(calls)
	got := map[string]int{}
	for call := range calls {
		got[call]++
	}
	for _, w := range []replica.Window{month, future} {
		for i := range 8 {
			key := fmt.Sprintf("%s/%d", w.Start.Format(time.DateOnly), i)
			if got[key] != 1 {
				t.Errorf("partition %s called %d times", key, got[key])
			}
		}
	}
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM replica_window_members`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("partition union count=%d: %v", count, err)
	}
}

func TestWindowSyncSplitsUnstableMonth(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	resource := replica.Orders
	month := replica.MonthWindow("created_at", time.Now())
	if _, err := replicasync.RequestWindows(ctx, pool, firstReplicaAccount, resource, []replica.Window{month}, time.Now); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE replica_window_coverage SET unstable_runs=1 WHERE `+replica.WindowKeySQL, month.Key(firstReplicaAccount, resource)...); err != nil {
		t.Fatal(err)
	}
	fetch := func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		params, err := url.ParseQuery(req.RawQuery)
		if err != nil {
			return nil, err
		}
		day := params.Get("dataInicial")
		if day == params.Get("dataFinal") {
			return replyWindow(t, 0, 0, nil)
		}
		duplicate := fmt.Appendf(nil, `{"id":1,"numeroPedido":1,"dataCriacao":%q}`, day)
		return replyWindow(t, 0, 2, []json.RawMessage{duplicate, duplicate})
	}
	stop := startWindowRunner(t, pool, resource, fetch, func(_ jobs.Job, err error) { t.Log(err) })
	firstDay := replica.Window{DateField: month.DateField, Start: month.Start, End: month.Start.AddDate(0, 0, 1)}
	waitWindow(t, pool, resource, firstDay)
	stop()
	var split, proved bool
	if err := pool.QueryRow(ctx, `SELECT split,generation IS NOT NULL FROM replica_window_coverage WHERE `+replica.WindowKeySQL, month.Key(firstReplicaAccount, resource)...).Scan(&split, &proved); err != nil || !split || proved {
		t.Fatalf("month split=%t proved=%t: %v", split, proved, err)
	}
	var days int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica_window_coverage WHERE window_end=window_start+1`).Scan(&days); err != nil || days != int(month.End.Sub(month.Start)/(24*time.Hour)) {
		t.Fatalf("split days=%d: %v", days, err)
	}
}
