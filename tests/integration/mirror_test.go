//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestMirrorPages(t *testing.T) {
	e := newEnv(t, nil)
	first, second := companies[0], companies[1]
	credential, err := e.creds.Create(t.Context(), "mirror-reader")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, credential.Token)
	if err := e.creds.SetPermissions(t.Context(), credential.Credential.ID, []string{first, second}, []storage.OperationGrant{
		{OperationID: "ListarPedidosAction"},
		{OperationID: "ObterPedidoAction"},
	}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)

	type item struct {
		ID    int
		Conta string
	}
	for _, test := range []struct {
		name, accounts, route string
		limit, offset, total  int
		items                 []item
		calls                 int
	}{
		{"single", second, "/pedidos?limit=1", 1, 0, 2, []item{{1, second}}, 1},
		{"explicit", second + "," + first, "/pedidos?limit=2&offset=1", 2, 1, 4, []item{{2, first}, {1, second}}, 2},
		{"all", "", "/pedidos?limit=1&offset=3", 1, 3, 4, []item{{2, second}}, 2},
		{"limit reached before last account", "", "/pedidos?limit=1", 1, 0, 4, []item{{1, first}}, 2},
		{"past end", "", "/pedidos?limit=2&offset=5", 2, 5, 4, []item{}, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := e.olist.callCount()
			res := g.getAs(credential.Token, test.accounts, test.route)
			var data struct {
				Itens     []item
				Paginacao struct{ Limit, Offset, Total int }
			}
			if err := json.Unmarshal([]byte(res.body), &data); err != nil || res.status != http.StatusOK {
				t.Fatalf("status = %d, body = %s", res.status, res.body)
			}
			if !reflect.DeepEqual(data.Itens, test.items) || data.Paginacao.Limit != test.limit ||
				data.Paginacao.Offset != test.offset || data.Paginacao.Total != test.total {
				t.Fatalf("page = %+v, items = %+v", data.Paginacao, data.Itens)
			}
			if calls := e.olist.callCount() - before; calls != test.calls {
				t.Fatalf("calls = %d, want %d", calls, test.calls)
			}
		})
	}

	before := e.olist.callCount()
	e.assertError(g.getAs(credential.Token, "", "/pedidos/1"), http.StatusBadRequest, "invalid_request")
	e.assertError(g.getAs(credential.Token, first+","+companies[2], "/pedidos"), http.StatusNotFound, "account_not_found")
	e.assertError(g.getAs(credential.Token, first+",unknown", "/pedidos"), http.StatusNotFound, "account_not_found")
	if e.olist.callCount() != before {
		t.Fatal("refused request reached Olist")
	}
	e.olist.script(second, fault{shortPage: true})
	e.assertError(g.getAs(credential.Token, "", "/pedidos"), http.StatusBadGateway, "upstream_invalid_response")
}
