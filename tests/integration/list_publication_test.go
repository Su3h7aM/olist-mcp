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

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestGrowingListSweepPublishes(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var offsets []int
	fetch := func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		params, err := url.ParseQuery(req.RawQuery)
		if err != nil {
			return nil, err
		}
		offset, err := strconv.Atoi(params.Get("offset"))
		if err != nil || req.Path != "/pedidos" || params.Has("dataAtualizacao") {
			return nil, fmt.Errorf("unexpected list request %s %s", req.Path, req.RawQuery)
		}
		offsets = append(offsets, offset)
		return growingOrderPage(t, offset, 295+len(offsets)), nil
	}
	kind := replicasync.JobKind(replica.Orders)
	handlers := replicasync.HandlersWithClock(pool, fetch, time.Now)
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		wakeTestJob(t, ctx, pool, kind)
		driveMap(t, ctx, queue, map[string]jobs.Handler{kind: handlers[kind]}, 1, nil)
	}
	var completedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT list_observed_at FROM replica_coverage WHERE account_id=$1 AND resource=$2`,
		firstReplicaAccount, replica.Orders.Name).Scan(&completedAt); err != nil {
		t.Fatal(err)
	}
	if completedAt == nil {
		t.Fatalf("growing list has no completed observation after offsets %v", offsets)
	}
	if len(offsets) != 3 || offsets[0] != 0 || offsets[1] != 100 || offsets[2] != 198 {
		t.Fatalf("growing list offsets = %v, want [0 100 198]", offsets)
	}
	if finished := splitCheckpoint(t, ctx, pool, firstReplicaAccount, kind); finished.Stage != "" || finished.Total != 298 {
		t.Fatalf("growing list ended at stage %q with %d distinct rows", finished.Stage, finished.Total)
	}
}

func growingOrderPage(t *testing.T, offset, total int) *olist.Response {
	t.Helper()
	const limit = 100
	page := replica.ListPage{Items: []json.RawMessage{}}
	page.Page.Limit, page.Page.Offset, page.Page.Total = limit, int64(offset), int64(total)
	for i := offset; i < min(total, offset+limit); i++ {
		page.Items = append(page.Items, json.RawMessage(fmt.Sprintf(`{"id":%d,"numeroPedido":%d}`, i+1, i+1)))
	}
	body, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	return &olist.Response{Status: http.StatusOK, Body: body}
}

func TestIncrementalListMergesWithoutFullSweep(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	kind := replicasync.JobKind(replica.Orders)
	var full, partial int
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		params, err := url.ParseQuery(req.RawQuery)
		if err != nil {
			return nil, err
		}
		body := splitOrderListBody(42, 10)
		if params.Has("dataAtualizacao") {
			partial++
			body = `{"itens":[{"id":42,"numeroPedido":77},{"id":3,"numeroPedido":3}],"paginacao":{"limit":100,"offset":0,"total":2}}`
		} else {
			full++
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	list := map[string]jobs.Handler{kind: handlers[kind]}
	driveMap(t, ctx, queue, list, 2, nil)
	fullState := splitCheckpoint(t, ctx, pool, firstReplicaAccount, kind)
	before, _ := splitCoverage(t, ctx, pool, firstReplicaAccount, replica.Orders.Name)
	wakeTestJob(t, ctx, pool, kind)
	driveMap(t, ctx, queue, list, 2, nil)
	after, _ := splitCoverage(t, ctx, pool, firstReplicaAccount, replica.Orders.Name)
	if !after.After(before) {
		t.Fatalf("incremental completion time = %v, must be after %v", after, before)
	}
	if next := splitNextRun(t, ctx, pool, firstReplicaAccount, kind); next.Before(after.Add(7 * time.Minute)) {
		t.Fatalf("incremental completion scheduled an immediate list: %v", next)
	}
	read := query.NewOrders(pool)
	assertPublishedOrders(t, read, 3, nil, []int{3, 42, 10})
	assertPublishedOrders(t, read, 1, url.Values{"numero": {"77"}}, []int{42})
	wakeTestJob(t, ctx, pool, kind)
	driveMap(t, ctx, queue, list, 2, nil)
	if saved := splitCheckpoint(t, ctx, pool, firstReplicaAccount, kind); saved.Sweep != 0 || !saved.LastFull.Equal(fullState.LastFull) || full != 1 || partial != 2 {
		t.Fatalf("next run: full calls=%d, incremental calls=%d, sweep=%d, last full=%v", full, partial, saved.Sweep, saved.LastFull)
	}
}

func TestPublishedListStaysReadableDuringSweep(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	kind := replicasync.JobKind(replica.Orders)
	var calls int
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		calls++
		switch calls {
		case 1:
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitOrderListBody(42, 801))}, nil
		case 2:
			return growingOrderPage(t, 0, 101), nil
		case 3:
			return growingOrderPage(t, 100, 101), nil
		default:
			return nil, fmt.Errorf("unexpected list request %s %s", req.Path, req.RawQuery)
		}
	})
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	list := map[string]jobs.Handler{kind: handlers[kind]}
	driveMap(t, ctx, queue, list, 2, nil)
	before, _ := splitCoverage(t, ctx, pool, firstReplicaAccount, replica.Orders.Name)
	// Make a second full sweep due. Its start and first page must leave the
	// published rows and their filters unchanged.
	if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=checkpoint-'LastFull',next_run_at=statement_timestamp()
 WHERE account_id=$1 AND kind=$2`, firstReplicaAccount, kind); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, list, 2, nil)
	read := query.NewOrders(pool)
	assertPublishedOrders(t, read, 2, nil, []int{42, 801})
	assertPublishedOrders(t, read, 2, url.Values{"situacao": {"3"}}, []int{42, 801})

	observe := replicasync.NewReadThrough(pool)
	rev, err := observe.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	params := url.Values{"situacao": {"3"}}
	if err := observe.Record(ctx, firstReplicaAccount, replica.ListOrders, 0, rev, params, []byte(splitOrderListBody(802, 42))); err != nil {
		t.Fatal(err)
	}
	assertPublishedOrders(t, read, 3, nil, []int{42, 801, 802})
	still, _ := splitCoverage(t, ctx, pool, firstReplicaAccount, replica.Orders.Name)
	if !still.Equal(before) {
		t.Fatalf("partial observation renewed list freshness: %v -> %v", before, still)
	}
	// Age the active sweep's start on the database clock. A sweep can take
	// longer than the freshness interval and still publish a fresh list.
	var lastPageAfter time.Time
	if err := pool.QueryRow(ctx, `UPDATE jobs SET checkpoint=jsonb_set(checkpoint,'{Started}',to_jsonb(statement_timestamp()-interval '1 hour'))
 WHERE account_id=$1 AND kind=$2 RETURNING statement_timestamp()`, firstReplicaAccount, kind).Scan(&lastPageAfter); err != nil {
		t.Fatal(err)
	}
	driveMap(t, ctx, queue, list, 1, nil)
	completed, _ := splitCoverage(t, ctx, pool, firstReplicaAccount, replica.Orders.Name)
	if completed.Before(lastPageAfter) {
		t.Fatalf("published list age uses sweep start: completion %v, last page after %v", completed, lastPageAfter)
	}
	assertPublishedOrders(t, read, 102, url.Values{"limit": {"3"}, "offset": {"99"}}, []int{100, 101, 802})
	assertPublishedOrders(t, read, 2, params, []int{42, 802})
}

func assertPublishedOrders(t *testing.T, read *query.Orders, total int64, params url.Values, ids []int) {
	t.Helper()
	body, err := read.Read(t.Context(), firstReplicaAccount, replica.ListOrders, 0, params)
	if err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items     []struct{ ID int } `json:"itens"`
		Paginacao struct{ Total int64 }
	}
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatalf("read published orders: %s: %v", body, err)
	}
	got := make([]int, 0, len(page.Items))
	for _, item := range page.Items {
		got = append(got, item.ID)
	}
	if page.Paginacao.Total != total || !slices.Equal(got, ids) {
		t.Fatalf("published page %v has total %d and IDs %v, want total %d and IDs %v", params, page.Paginacao.Total, got, total, ids)
	}
}
