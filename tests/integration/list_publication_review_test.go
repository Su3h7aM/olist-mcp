//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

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
