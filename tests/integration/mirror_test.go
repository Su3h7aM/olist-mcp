//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestMirrorPages(t *testing.T) {
	e := newEnv(t, nil)
	first, second := companies[0], companies[1]
	credential, err := e.creds.Create(t.Context(), admin.Actor{}, "mirror-reader")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, credential.Token)
	if err := e.creds.SetPermissions(t.Context(), admin.Actor{}, credential.Credential.ID, []string{first, second}, []storage.OperationGrant{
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
	e.olist.script(second, fault{status: http.StatusNotFound})
	if res := g.getAs(credential.Token, "", "/pedidos?limit=1"); res.status != http.StatusNotFound {
		t.Fatalf("account failure returned %d: %s", res.status, res.body)
	}
}

func TestMirrorAppliesEachAccountGrant(t *testing.T) {
	e := newEnv(t, nil)
	first, second := companies[0], companies[1]
	credential, err := e.creds.Create(t.Context(), admin.Actor{}, "scoped-reader")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, credential.Token)
	if err := e.creds.SetPermissions(t.Context(), admin.Actor{}, credential.Credential.ID, []string{first, second}, []storage.OperationGrant{
		{AccountSlug: first, OperationID: "ListarContasReceberAction", FixedFilters: map[string][]string{"situacao": {"atrasadas"}, "limit": {"1"}}},
		{AccountSlug: second, OperationID: "ListarContasReceberAction", FixedFilters: map[string][]string{"situacao": {"pago"}}},
		{AccountSlug: first, OperationID: "ListarPedidosAction"},
	}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)

	res := g.getAs(credential.Token, "", "/contas-receber?offset=1")
	var body struct {
		Itens     []struct{ Conta string }
		Paginacao struct{ Total int }
	}
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &body) != nil ||
		body.Paginacao.Total != 3 || len(body.Itens) != 2 || body.Itens[0].Conta != second || body.Itens[1].Conta != second {
		t.Fatalf("status = %d, body = %s", res.status, res.body)
	}
	for slug, expected := range map[string]string{first: "atrasadas", second: "pago"} {
		calls := e.olist.callsOf(slug)
		if len(calls) != 1 {
			t.Fatalf("%s: calls = %d", slug, len(calls))
		}
		query, err := url.ParseQuery(calls[0].query)
		if err != nil || query.Get("situacao") != expected || query.Has("contas") ||
			slug == first && (query.Get("limit") != "1" || query.Get("offset") != "0") {
			t.Fatalf("%s: query = %v, error = %v", slug, query, err)
		}
	}

	e.assertError(g.getAs(credential.Token, second, "/pedidos"), http.StatusForbidden, "operation_not_allowed")
	e.assertError(g.getAs(credential.Token, "", "/contas-receber?situacao=pago"), http.StatusForbidden, "filter_not_allowed")
	if e.olist.callCount() != 2 {
		t.Fatal("refused requests reached Olist")
	}
	// Without contas, only the accounts where the operation is granted are read.
	e.assertData(g.getAs(credential.Token, "", "/pedidos"), first, "/pedidos")
	if len(e.olist.callsOf(second)) != 1 {
		t.Fatal("a list without contas read an account without the grant")
	}
	e.assertData(g.getAs(credential.Token, first, "/pedidos"), first, "/pedidos")
}

func TestMirrorInvoiceDocumentAccessLog(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	credential, err := e.creds.Create(t.Context(), admin.Actor{}, "invoice-reader")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, credential.Token)
	if err := e.creds.SetPermissions(t.Context(), admin.Actor{}, credential.Credential.ID, []string{account}, []storage.OperationGrant{
		{OperationID: "ObterNotaFiscalAction"},
	}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(account)

	const query = "format=pdf&layout=S"
	res := g.getAs(credential.Token, account, "/notas/7/comprovante?"+query)
	if res.status != http.StatusOK || res.header.Get("Content-Type") != "application/pdf" || res.body != invoiceDocumentBody {
		t.Fatalf("response: %d %v %q", res.status, res.header, res.body)
	}
	g.stop() // Flush the access log before counting its rows.
	rows, err := e.store.ListAccessLogs(t.Context(), storage.AccessLogFilter{OperationID: "ObterComprovanteNotaFiscalAction"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("access log rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row.Status != http.StatusOK || row.AccountSlug != account || row.QueryString != query || row.Attempts != 1 || row.ReadSource != "live" || row.ResponseBytes != int64(len(invoiceDocumentBody)) {
		t.Errorf("access log row: %+v", row)
	}
}
