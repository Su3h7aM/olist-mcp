//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestStandaloneReferenceSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var omit atomic.Bool
	var depositDetails atomic.Int32
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		if account != firstReplicaAccount {
			return nil, fmt.Errorf("unexpected account %q", account)
		}
		var body string
		switch req.Path {
		case "/vendedores":
			if !strings.Contains(req.RawQuery, "limit=100") || !strings.Contains(req.RawQuery, "offset=0") {
				return nil, fmt.Errorf("unexpected seller paging: %q", req.RawQuery)
			}
			if omit.Load() {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
			} else {
				body = `{"itens":[{"id":7,"contato":{"id":6,"nome":"Listed seller"},"situacao":"A"}],"paginacao":{"limit":100,"offset":0,"total":1}}`
			}
		case "/depositos":
			if req.RawQuery != "" {
				return nil, fmt.Errorf("unexpected deposit paging: %q", req.RawQuery)
			}
			body = `[{"id":8,"descricao":"Listed deposit","tipo":"P","padrao":true}]`
		case "/depositos/8":
			depositDetails.Add(1)
			body = `{"id":8,"descricao":"Deposit detail","tipo":"P","padrao":true}`
		case "/pedidos":
			body = `{"itens":[{"id":42,"numeroPedido":11,"vendedor":{"id":7,"nome":"Embedded seller"}}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		case "/pedidos/42":
			body = `{"id":42,"numeroPedido":11,"vendedor":{"id":7,"nome":"Embedded seller"},"deposito":{"id":8,"nome":"Embedded deposit"}}`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	newSyncQueue(t, pool, handlers)
	run := func(resource replica.Resource, after time.Time) time.Time {
		return runResourceSync(t, ctx, pool, queue, firstReplicaAccount, resource, after)
	}
	seller := replica.SyncedResource("sellers")
	deposit := replica.SyncedResource("deposits")
	sellerSync := run(seller, time.Time{})
	depositSync := run(deposit, time.Time{})
	var sellerID, depositID int64
	var name string
	if err := pool.QueryRow(ctx, `SELECT id,name FROM replica.sellers WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount).Scan(&sellerID, &name); err != nil || name != "Listed seller" {
		t.Fatalf("seller list gave %q: %v", name, err)
	}
	if err := pool.QueryRow(ctx, `SELECT id,description FROM replica.deposits WHERE account_id=$1 AND olist_id=8`, firstReplicaAccount).Scan(&depositID, &name); err != nil || name != "Listed deposit" {
		t.Fatalf("deposit list gave %q: %v", name, err)
	}
	run(replica.Orders, time.Time{})
	run(deposit, depositSync)
	var linkedSeller, linkedDeposit int64
	var sellerName, depositName, depositListName string
	err := pool.QueryRow(ctx, `SELECT s.id,d.id,s.name,d.description,d.list_item->>'descricao' FROM replica.orders o
 JOIN replica.sellers s ON s.id=o.seller_id JOIN replica.deposits d ON d.id=o.deposit_id WHERE o.olist_id=42`).Scan(&linkedSeller, &linkedDeposit, &sellerName, &depositName, &depositListName)
	if err != nil || linkedSeller != sellerID || linkedDeposit != depositID || sellerName != "Listed seller" || depositName != "Deposit detail" || depositListName != "Listed deposit" || depositDetails.Load() != 1 {
		t.Fatalf("order references: seller %d %q, deposit %d %q (list %q), detail calls %d: %v", linkedSeller, sellerName, linkedDeposit, depositName, depositListName, depositDetails.Load(), err)
	}
	omit.Store(true)
	for wantMissed := 1; wantMissed <= 2; wantMissed++ {
		sellerSync = run(seller, sellerSync)
		var missed int
		var deleted bool
		err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.sellers WHERE id=$1`, sellerID).Scan(&missed, &deleted)
		if err != nil || missed != wantMissed || deleted != (wantMissed == 2) {
			t.Fatalf("sweep %d: missed %d, deleted %t: %v", wantMissed, missed, deleted, err)
		}
	}
}

func TestPaymentFormMultipleStubSurvivesSweeps(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	_, err := pool.Exec(ctx, `INSERT INTO replica.payment_forms (account_id,olist_id,raw,revision) VALUES ($1,1,'{}',1)`, firstReplicaAccount)
	if err != nil {
		t.Fatal(err)
	}
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/formas-recebimento", "/formas-pagamento":
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)}, nil
		case "/formas-recebimento/1", "/formas-pagamento/1":
			return &olist.Response{Status: http.StatusNotFound}, nil
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
	})
	newSyncQueue(t, pool, handlers)
	var after time.Time
	for range 3 {
		after = runResourceSync(t, ctx, pool, queue, firstReplicaAccount, replica.PaymentForms, after)
	}
	var deleted bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.payment_forms WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount).Scan(&deleted); err != nil || deleted {
		t.Fatalf("multiple form deleted=%t: %v", deleted, err)
	}
}
