//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestOrderMirrorReplicaParity(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.mu.Lock()
	e.olist.contractOrders = true
	e.olist.mu.Unlock()
	first, second := companies[0], companies[1]
	issueToken := func(name string, grants []storage.ModuleGrant) string {
		return e.credential(name, []string{first, second}, grants...).Token
	}
	token := issueToken("order-reader", []storage.ModuleGrant{{Module: "orders", Level: catalog.Read}})
	fixed := issueToken("order-filter", []storage.ModuleGrant{
		filteredGrant(first, replica.ListOrders, map[string][]string{"situacao": {"3"}}),
		filteredGrant(second, replica.ListOrders, map[string][]string{"nomeCliente": {"Example"}}),
	})
	g := e.start()
	g.authorize(first, second)
	compare := mirrorParity(t, e, g, "/pedidos")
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
	waitForSync := e.listenForChange(`AFTER INSERT OR UPDATE ON replica_coverage
 FOR EACH ROW WHEN (NEW.resource = 'orders' AND NEW.initial_load_done)`)
	enqueueSync(t, e.pool, replica.Orders, e.ids[first])
	waitForSync()
	// Order 2 reached the replica through the Gateway's sync worker.
	compare(token, first, "/pedidos/2", "/pedidos/2", 0)
	compare(token, first, "/pedidos", "/pedidos", 0)
}

// A list of more than one account is one page over the accounts in their order.
// Every other route takes exactly one account.
func TestMultiAccountPassthrough(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_RETRY_ATTEMPTS": "1"})
	first, second, third := companies[0], companies[1], companies[2]
	overdue := map[string][]string{"situacao": {"atrasadas"}}
	grants := []storage.ModuleGrant{
		{AccountSlug: first, Module: "orders", Level: catalog.Read},
		{AccountSlug: second, Module: "orders", Level: catalog.Read},
	}
	for _, account := range []string{first, second, third} {
		grants = append(grants, filteredGrant(account, replica.ListReceivables, overdue))
	}
	token := e.writer([]string{first, second, third}, grants...)
	g := e.start()
	g.authorize(first, second, third)
	// read returns the answer and the upstream calls that it made.
	read := func(accounts, route string) (response, []call) {
		t.Helper()
		before := e.olist.callCount()
		res := g.getAs(token, accounts, route)
		for _, secret := range e.provider.knownSecrets() {
			if strings.Contains(res.body, secret) || strings.Contains(fmt.Sprint(res.header), secret) {
				t.Errorf("%s: the response holds a token", route)
			}
		}
		e.olist.mu.Lock()
		defer e.olist.mu.Unlock()
		return res, slices.Clone(e.olist.calls[before:])
	}

	// The third account has no order grant, so a list without contas leaves it out.
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"span", "limit=3&offset=0", []string{first + "/1", first + "/2", second + "/1"}},
		{"middle", "limit=2&offset=1", []string{first + "/2", second + "/1"}},
		{"second", "limit=2&offset=2", []string{second + "/1", second + "/2"}},
		{"past end", "limit=2&offset=8", []string{}},
	} {
		res, calls := read("", "/pedidos?"+tc.query)
		var page struct {
			Itens     []map[string]any
			Paginacao struct{ Total int }
		}
		if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &page) != nil || page.Itens == nil || page.Paginacao.Total != 4 {
			t.Fatalf("%s: %d %s", tc.name, res.status, res.body)
		}
		got := []string{}
		for _, item := range page.Itens {
			got = append(got, fmt.Sprint(item["conta"], "/", item["id"]))
			if item["descrição"] != "ação" || item["valor"] != 12.5 || item["caminho"] != "/pedidos" {
				t.Errorf("%s: the merge changed an item: %v", tc.name, item)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: items = %v, want %v", tc.name, got, tc.want)
		}
		if len(calls) != 2 || calls[0].company != first || calls[1].company != second {
			t.Errorf("%s: upstream calls = %+v", tc.name, calls)
		}
	}

	// A subset reads only its accounts, with the fixed filter of each.
	subset, calls := read(second+","+first, "/contas-receber?limit=2")
	if subset.status != http.StatusOK || len(calls) != 2 || calls[0].company == calls[1].company {
		t.Fatalf("subset: %d %s, calls %+v", subset.status, subset.body, calls)
	}
	for _, c := range calls {
		query := must1(url.ParseQuery(c.query))(t)
		if c.company == third || query.Get("situacao") != "atrasadas" || query.Has("contas") {
			t.Errorf("subset call of %s = %v", c.company, query)
		}
	}

	// One failed account fails the whole page: no partial result.
	e.olist.script(second, fault{status: http.StatusInternalServerError})
	if res, _ := read("", "/pedidos?limit=2"); res.status < 400 || strings.Contains(res.body, "itens") || strings.Contains(res.body, "caminho") {
		t.Fatalf("partial page: %d %s", res.status, res.body)
	}

	before := e.olist.callCount()
	nothing := e.writer([]string{})
	for _, route := range []struct{ method, path, body string }{
		{http.MethodGet, "/pedidos/7", ""},
		{http.MethodPost, "/orcamentos", `{}`},
		{http.MethodPut, "/orcamentos/7", `{}`},
		{http.MethodDelete, "/orcamentos/7", ""},
	} {
		single := e.writer([]string{first, second}, writeGrant(route.method, route.path, first), writeGrant(route.method, route.path, second))
		for _, accounts := range []string{"", first + "," + second} {
			res := g.send(g.writeRequest(single, accounts, route.method, route.path, "single-account", route.body))
			e.assertError(res, http.StatusBadRequest, "invalid_request")
			if !strings.Contains(res.body, "exactly one account is required") {
				t.Errorf("%s %s contas=%q: %s", route.method, route.path, accounts, res.body)
			}
		}
		e.assertError(g.send(g.writeRequest(nothing, "", route.method, route.path, "no-account", route.body)),
			http.StatusForbidden, "operation_not_allowed")
	}
	if got := e.olist.callCount(); got != before {
		t.Errorf("refused requests made %d upstream calls", got-before)
	}

	// The access log names the fixed filter of each account of the subset.
	g.stop()
	want := map[string][]string{first + ".situacao": {"atrasadas"}, second + ".situacao": {"atrasadas"}}
	for _, row := range must1(e.store.ListAccessLogs(t.Context(), storage.AccessLogFilter{Limit: 100}))(t) {
		if row.RequestID == subset.header.Get("X-Request-Id") {
			if !reflect.DeepEqual(row.FixedFilters, want) {
				t.Errorf("logged fixed filters = %v, want %v", row.FixedFilters, want)
			}
			return
		}
	}
	t.Error("the subset read is not in the access log")
}
