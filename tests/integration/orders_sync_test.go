//go:build integration

package integration

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	ordersync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestOrderSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	jobID, err := queue.Enqueue(ctx, jobs.Request{Kind: ordersync.OrdersJob, AccountID: firstReplicaAccount, IdempotencyKey: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []string
	var window string
	service := ordersync.NewOrders(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		mu.Lock()
		defer mu.Unlock()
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
		case "/contatos", "/produtos":
			query, _ := url.ParseQuery(req.RawQuery)
			name := "dataAtualizacao"
			if req.Path == "/produtos" {
				name = "dataAlteracao"
			}
			if query.Get(name) != window {
				return nil, errors.New("wrong dependency window")
			}
			if req.Path == "/contatos" {
				return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[{"id":7},{"id":99}],"paginacao":{"limit":100,"offset":0,"total":2}}`)}, nil
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)}, nil
		case "/contatos/7":
			if window != "" {
				return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":7,"nome":"Updated"}`)}, nil
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":7,"nome":"Standalone"}`)}, nil
		case "/produtos/3":
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":3,"sku":"full-sku"}`)}, nil
		default:
			return nil, errors.New("unexpected order sync path")
		}
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, map[string]jobs.Handler{ordersync.OrdersJob: service.Run})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	wait := func(after time.Time) time.Time {
		t.Helper()
		deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		for deadline.Err() == nil {
			var latest time.Time
			err := pool.QueryRow(deadline, `SELECT last_sync FROM replica_coverage WHERE account_id=$1 AND resource='pedido' AND initial_load_done AND last_sync>$2`, firstReplicaAccount, after).Scan(&latest)
			if err == nil {
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state string
		var cp []byte
		_ = pool.QueryRow(ctx, "SELECT state,checkpoint FROM jobs WHERE id=$1", jobID).Scan(&state, &cp)
		t.Fatalf("sync did not finish: state %s, checkpoint %s", state, cp)
		return time.Time{}
	}
	initial := wait(time.Unix(0, 0))
	var name, sku string
	if err := pool.QueryRow(ctx, `SELECT c.nome,p.sku FROM replica.pedido o JOIN replica.contato c ON c.id=o.contato_id
 JOIN replica.pedido_item i ON i.pedido_id=o.id JOIN replica.produto p ON p.id=i.produto_id WHERE o.olist_id=42`).Scan(&name, &sku); err != nil || name != "Standalone" || sku != "full-sku" {
		t.Fatalf("resolved dependencies %q %q: %v", name, sku, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE jobs SET next_run_at=statement_timestamp() WHERE id=$1", jobID); err != nil {
		t.Fatal(err)
	}
	wait(initial)
	if err := pool.QueryRow(ctx, `SELECT nome FROM replica.contato WHERE olist_id=7 AND account_id=$1`, firstReplicaAccount).Scan(&name); err != nil || name != "Updated" {
		t.Fatalf("incremental contact = %q: %v", name, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(calls) != 8 || calls[6] != "/contatos/7" || calls[0] != "/pedidos" || calls[1] != "/pedidos/42" || calls[4] != "/pedidos" {
		t.Fatalf("sync calls %v", calls)
	}
	day, err := time.Parse(time.DateOnly, window)
	if err != nil || day.After(initial.Add(-48*time.Hour)) {
		t.Fatalf("missing overlap: %q", window)
	}
}
