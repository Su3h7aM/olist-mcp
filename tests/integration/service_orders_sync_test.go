//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestServiceOrderSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	kind := replicasync.JobKind(replica.ServiceOrders)
	operation, _ := catalog.ByID(replica.ListServiceOrders)
	partition, _ := operation.QueryParameter("situacao")
	var requested []string
	handlers := syncTestHandlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		query, err := url.ParseQuery(req.RawQuery)
		status := query.Get("situacao")
		if account != firstReplicaAccount || req.Path != "/ordem-servico" || err != nil ||
			query.Get("limit") != "100" || query.Get("offset") != "0" || !slices.Contains(partition.Enum, status) {
			return nil, fmt.Errorf("unexpected service order request: %s %s", req.Path, req.RawQuery)
		}
		requested = append(requested, status)
		page := emptyPage
		if status == "3" || status == "6" {
			page = `{"itens":[{"id":42,"situacao":6,"numeroOrdemServico":"OS-42"}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		}
		return answer(page), nil
	})
	enqueueSync(t, pool, replica.ServiceOrders, firstReplicaAccount)
	runBackoffSteps(t, pool, handlers, kind, len(partition.Enum)+1)
	if !slices.Equal(requested, partition.Enum) {
		t.Fatalf("requested status partitions = %v, want %v", requested, partition.Enum)
	}
	checkpoint := splitCheckpoint(t, pool, firstReplicaAccount, kind)
	if checkpoint.Stage != "" || checkpoint.Total != 1 {
		t.Fatalf("sweep stage = %q, unique orders = %d", checkpoint.Stage, checkpoint.Total)
	}
	if ids := queryValue[[]int64](t, pool, `SELECT array_agg(olist_id ORDER BY olist_id) FROM replica.service_orders WHERE account_id=$1`,
		firstReplicaAccount); !slices.Equal(ids, []int64{42}) {
		t.Fatalf("stored service orders = %v", ids)
	}
}
