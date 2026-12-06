//go:build integration

package integration

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	ordersync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestOrderSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	_, err := queue.Enqueue(ctx, jobs.Request{Kind: ordersync.JobKind(replica.Orders), AccountID: firstReplicaAccount, IdempotencyKey: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	var window string
	handlers := ordersync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		if account != firstReplicaAccount {
			return nil, errors.New("wrong account")
		}
		calls = append(calls, req.Path)
		switch req.Path {
		case "/pedidos":
			query, _ := url.ParseQuery(req.RawQuery)
			if query.Get("limit") != strconv.Itoa(ordersync.PageSize) || query.Get("offset") != "0" {
				return nil, errors.New("wrong page")
			}
			if value := query.Get("dataAtualizacao"); value != "" {
				window = value
				return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)}, nil
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[{"id":42,"numeroPedido":11,"situacao":3,"cliente":{"id":7,"nome":"Listed"}}],"paginacao":{"limit":100,"offset":0,"total":1}}`)}, nil
		case "/pedidos/42":
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":42,"numeroPedido":11,"cliente":{"id":7,"nome":"Embedded"},"itens":[{"produto":{"id":3,"sku":"sku"},"quantidade":2}]}`)}, nil
		case "/contatos/7":
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":7,"nome":"Standalone"}`)}, nil
		case "/produtos/3":
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":3,"sku":"full-sku"}`)}, nil
		default:
			return nil, errors.New("unexpected order sync path")
		}
	})
	listKind := ordersync.JobKind(replica.Orders)
	detailKind := ordersync.DetailJobKind(replica.Orders)
	runBackoffSteps(t, pool, handlers, listKind, 2)
	runBackoffSteps(t, pool, handlers, detailKind, 2)
	initial, _ := splitCoverage(t, ctx, pool, firstReplicaAccount, replica.Orders.Name)
	var name, sku string
	if err := pool.QueryRow(ctx, `SELECT c.name,p.sku FROM replica.orders o JOIN replica.contacts c ON c.id=o.contact_id
 JOIN replica.order_items i ON i.order_id=o.id JOIN replica.products p ON p.id=i.product_id WHERE o.olist_id=42`).Scan(&name, &sku); err != nil || name != "Standalone" || sku != "full-sku" {
		t.Fatalf("resolved dependencies %q %q: %v", name, sku, err)
	}
	runBackoffSteps(t, pool, handlers, listKind, 2)
	if len(calls) != 5 || calls[0] != "/pedidos" || calls[1] != "/pedidos/42" || calls[4] != "/pedidos" {
		t.Fatalf("sync calls %v", calls)
	}
	day, err := time.Parse(time.DateOnly, window)
	if err != nil || day.After(initial.Add(-48*time.Hour)) {
		t.Fatalf("missing overlap: %q", window)
	}
}
