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
