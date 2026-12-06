//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestServiceOrderSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	kind := replicasync.JobKind(replica.ServiceOrders)
	operation, _ := catalog.ByID(replica.ListServiceOrders)
	partition, _ := operation.QueryParameter("situacao")
	var requested []string
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		query, err := url.ParseQuery(req.RawQuery)
		status := query.Get("situacao")
		if account != firstReplicaAccount || req.Path != "/ordem-servico" || err != nil ||
			query.Get("limit") != "100" || query.Get("offset") != "0" || !slices.Contains(partition.Enum, status) {
			return nil, fmt.Errorf("unexpected service order request: %s %s", req.Path, req.RawQuery)
		}
		requested = append(requested, status)
		page := `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
		if status == "3" || status == "6" {
			page = `{"itens":[{"id":42,"situacao":6,"numeroOrdemServico":"OS-42"}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(page)}, nil
	})
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	runBackoffSteps(t, pool, handlers, kind, len(partition.Enum)+1)
	if !slices.Equal(requested, partition.Enum) {
		t.Fatalf("requested status partitions = %v, want %v", requested, partition.Enum)
	}
	checkpoint := splitCheckpoint(t, ctx, pool, firstReplicaAccount, kind)
	if checkpoint.Stage != "" || checkpoint.Total != 1 {
		t.Fatalf("sweep stage = %q, unique orders = %d", checkpoint.Stage, checkpoint.Total)
	}
	var ids []int64
	if err := pool.QueryRow(ctx, `SELECT array_agg(olist_id ORDER BY olist_id) FROM replica.service_orders WHERE account_id=$1`,
		firstReplicaAccount).Scan(&ids); err != nil || !slices.Equal(ids, []int64{42}) {
		t.Fatalf("stored service orders = %v, error: %v", ids, err)
	}
}
