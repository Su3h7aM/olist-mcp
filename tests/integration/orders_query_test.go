//go:build integration

package integration

import (
	"encoding/json"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestOrderReplicaQueries(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	body := []byte(`{"itens":[{"id":42,"numeroPedido":1,"situacao":3,"origemPedido":0,"vendedor":{"id":4}},{"id":10,"numeroPedido":2,"situacao":1,"origemPedido":1,"vendedor":{"id":5}}],"paginacao":{"limit":100,"offset":0,"total":2}}`)
	page, err := replica.DecodeOrderPage(body, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := replica.ReserveOrderRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := replica.StartOrderSweep(ctx, tx, firstReplicaAccount, revision, false); err != nil {
			return err
		}
		if err := replica.StoreOrderPage(ctx, tx, firstReplicaAccount, page, revision, revision, false); err != nil {
			return err
		}
		if err := replica.CompleteOrderSweep(ctx, tx, firstReplicaAccount, revision, 2, false); err != nil {
			return err
		}
		return replica.Orders.ObserveList(ctx, tx, firstReplicaAccount, time.Now().UTC(), nil)
	}); err != nil {
		t.Fatal(err)
	}
	orders := query.NewOrders(pool)
	for _, tc := range []struct {
		params string
		ids    []int
		total  int64
	}{
		{"", []int{42, 10}, 2}, {"limit=1&offset=1", []int{10}, 2}, {"offset=8", []int{}, 2},
		{"numero=2", []int{10}, 1}, {"situacao=3", []int{42}, 1}, {"origemPedido=0", []int{42}, 1}, {"idVendedor=5&numero=2", []int{10}, 1},
		{"idVendedor=5&situacao=3", []int{}, 0},
	} {
		values, _ := url.ParseQuery(tc.params)
		result, err := orders.Read(ctx, firstReplicaAccount, replica.ListOrders, 0, values)
		if err != nil {
			t.Fatal(err)
		}
		var page replica.OrderPage
		if err := json.Unmarshal(result, &page); err != nil {
			t.Fatal(err)
		}
		ids := make([]int, 0, len(page.Items))
		for _, item := range page.Items {
			ids = append(ids, int(replica.ReferenceID(item)))
		}
		if !reflect.DeepEqual(ids, tc.ids) || page.Page.Total != tc.total {
			t.Fatalf("%q returned %s", tc.params, result)
		}
	}
	for _, request := range []struct{ account, params string }{
		{secondReplicaAccount, ""}, {firstReplicaAccount, "nomeCliente=Ann"}, {firstReplicaAccount, "orderBy=asc"}, {firstReplicaAccount, "limit=0"},
	} {
		values, _ := url.ParseQuery(request.params)
		result, err := orders.Read(ctx, request.account, replica.ListOrders, 0, values)
		if result != nil || err != nil {
			t.Fatalf("expected read-through, received %s: %v", result, err)
		}
	}
}
