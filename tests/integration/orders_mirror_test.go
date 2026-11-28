//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	ordersync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/tests/mockolist"
)

func TestOrderMirrorReplicaParity(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.mu.Lock()
	e.olist.contractOrders = true
	e.olist.mu.Unlock()
	first, second := companies[0], companies[1]
	issueToken := func(name string, grants []storage.OperationGrant) string {
		t.Helper()
		cred, err := e.creds.Create(t.Context(), admin.Actor{}, name)
		if err != nil {
			t.Fatal(err)
		}
		e.tokens = append(e.tokens, cred.Token)
		if err := e.creds.SetPermissions(t.Context(), admin.Actor{}, cred.Credential.ID, []string{first, second}, grants); err != nil {
			t.Fatal(err)
		}
		return cred.Token
	}
	token := issueToken("order-reader", []storage.OperationGrant{{OperationID: replica.ListOrders}, {OperationID: replica.GetOrder}, {OperationID: replica.GetOrderMarkers}})
	fixed := issueToken("order-filter", []storage.OperationGrant{
		{AccountSlug: first, OperationID: replica.ListOrders, FixedFilters: map[string][]string{"situacao": {"3"}}},
		{AccountSlug: second, OperationID: replica.ListOrders, FixedFilters: map[string][]string{"nomeCliente": {"Example"}}},
	})
	g := e.start()
	g.authorize(first, second)
	direct := func(account, path string) (int, any) {
		t.Helper()
		reply := httptest.NewRecorder()
		if !mockolist.ServeOrders(reply, httptest.NewRequest(http.MethodGet, path, nil), account) {
			t.Fatalf("fixture has no %s", path)
		}
		if reply.Code != http.StatusOK {
			return reply.Code, reply.Body.String()
		}
		var body any
		if err := json.Unmarshal(reply.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		switch result := body.(type) {
		case []any:
			for _, item := range result {
				item.(map[string]any)["conta"] = account
			}
		case map[string]any:
			if items, ok := result["itens"].([]any); ok && strings.SplitN(path, "?", 2)[0] == "/pedidos" {
				for _, item := range items {
					item.(map[string]any)["conta"] = account
				}
			}
		}
		return reply.Code, body
	}
	compare := func(token, account, path, upstream string, calls int) any {
		t.Helper()
		status, want := direct(account, upstream)
		before := e.olist.callCount()
		got := g.getAs(token, account, path)
		if got.status != status {
			t.Fatalf("%s status %d, want %d", path, got.status, status)
		}
		if used := e.olist.callCount() - before; used != calls {
			t.Fatalf("%s used %d upstream reads, want %d", path, used, calls)
		}
		if status != http.StatusOK {
			if got.body != want {
				t.Fatalf("%s body %q, want %q", path, got.body, want)
			}
			return nil
		}
		var body any
		if err := json.Unmarshal([]byte(got.body), &body); err != nil || !reflect.DeepEqual(body, want) {
			t.Fatalf("%s returned %s, want %+v (%v)", path, got.body, want, err)
		}
		return body
	}
	firstPage := compare(token, first, "/pedidos", "/pedidos", 1).(map[string]any)
	numero := int(firstPage["itens"].([]any)[0].(map[string]any)["numeroPedido"].(float64))
	compare(token, second, "/pedidos", "/pedidos", 1)
	for _, params := range []string{"", "limit=1", "offset=1", "limit=1&offset=1", "offset=99", "numero=" + strconv.Itoa(numero), "situacao=3", "origemPedido=0", "idVendedor=1", "situacao=1&idVendedor=1"} {
		path := "/pedidos?" + params
		compare(token, first, path, path, 0)
	}
	compare(fixed, first, "/pedidos", "/pedidos?situacao=3", 0)
	compare(fixed, second, "/pedidos", "/pedidos?nomeCliente=Example", 1)
	e.assertError(g.getAs(fixed, first, "/pedidos?situacao=1"), http.StatusForbidden, "filter_not_allowed")
	for _, params := range []string{"orderBy=asc", "nomeCliente=Example", "codigoCliente=example", "cpfCnpj=00000000000", "dataInicial=2026-01-01", "dataFinal=2026-02-01", "dataAtualizacao=2026-01-01", "numeroPedidoEcommerce=SHOP-1", "marcadores=Example"} {
		path := "/pedidos?" + params
		compare(token, first, path, path, 1)
		calls := e.olist.callsOf(first)
		want, _ := url.ParseQuery(params)
		got, _ := url.ParseQuery(calls[len(calls)-1].query)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("fallback applied %v, want %v", got, want)
		}
	}
	compare(token, first, "/pedidos/1", "/pedidos/1", 1)
	compare(token, first, "/pedidos/1", "/pedidos/1", 0)
	compare(token, second, "/pedidos/1", "/pedidos/1", 1)
	compare(token, second, "/pedidos/1", "/pedidos/1", 0)
	compare(token, first, "/pedidos/1/marcadores", "/pedidos/1/marcadores", 0)
	compare(token, first, "/pedidos/2/marcadores", "/pedidos/2/marcadores", 1)
	compare(token, first, "/pedidos/2/marcadores", "/pedidos/2/marcadores", 0)
	compare(token, first, "/pedidos/999", "/pedidos/999", 1)
	before := e.olist.callCount()
	res := g.getAs(token, second+","+first, "/pedidos?limit=2&offset=1")
	var merged struct {
		Itens []struct {
			ID    int
			Conta string
		}
		Paginacao struct{ Total int }
	}
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &merged) != nil || len(merged.Itens) != 2 ||
		merged.Itens[0].Conta != first || merged.Itens[0].ID != 2 || merged.Itens[1].Conta != second || merged.Itens[1].ID != 1 || merged.Paginacao.Total != 4 || e.olist.callCount() != before {
		t.Fatalf("combined replica page returned %s", res.body)
	}
	if res := g.getAs(token, first, "/pedidos?limit=101"); res.status != http.StatusBadRequest || !strings.Contains(res.body, "invalid page") {
		t.Fatalf("invalid page: %d %s", res.status, res.body)
	}
	queue := jobs.NewQueue(e.pool)
	if _, err := queue.Enqueue(t.Context(), jobs.Request{Kind: ordersync.OrdersJob, IdempotencyKey: ordersync.OrdersJob, AccountID: e.ids[first]}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		var done bool
		err := e.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica_coverage WHERE account_id=$1 AND resource='pedido' AND initial_load_done)`, e.ids[first]).Scan(&done)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Order 2 reached the replica through the Gateway's sync worker.
	compare(token, first, "/pedidos/2", "/pedidos/2", 0)
	compare(token, first, "/pedidos", "/pedidos", 0)
}
