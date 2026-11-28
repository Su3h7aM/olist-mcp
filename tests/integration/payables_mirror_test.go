//go:build integration

package integration

import (
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/tests/mockolist"
)

func TestPayablesMirrorParity(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.mu.Lock()
	e.olist.contractPayables = true
	e.olist.mu.Unlock()
	first, second := companies[0], companies[1]
	cred, err := e.creds.Create(t.Context(), admin.Actor{}, "payables partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, cred.Token)
	grants := []storage.OperationGrant{
		{AccountSlug: first, OperationID: replica.ListPayables, FixedFilters: map[string][]string{"situacao": {"atrasadas"}}},
		{AccountSlug: second, OperationID: replica.ListPayables, FixedFilters: map[string][]string{"idContato": {"2"}}},
	}
	if err := e.creds.SetPermissions(t.Context(), admin.Actor{}, cred.Credential.ID, []string{first, second}, grants); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	const list = "/contas-pagar"
	const detail = list + "/1"
	const markers = detail + "/marcadores"
	compare := mirrorParity(t, e, g, list, mockolist.ServePayables)
	for _, account := range []string{first, second} {
		for _, path := range []string{list, detail, markers} {
			compare(e.serviceToken, account, path, path, 1)
			compare(e.serviceToken, account, path, path, 0)
		}
	}
	for _, params := range []string{"limit=1", "offset=1", "limit=1&offset=1", "offset=99", "situacao=aberto", "situacao=pago",
		"situacao=parcial", "situacao=cancelada", "situacao=prevista", "situacao=emissao", "idContato=1", "idContato=999",
		"idContato=1&situacao=aberto&limit=1", "idContato=2&situacao=aberto"} {
		path := list + "?" + params
		compare(e.serviceToken, first, path, path, 0)
	}
	for _, params := range []string{"nomeCliente=Fictional", "cpfCnpj=00000000000", "situacao=atrasadas", "dataInicialEmissao=2026-01-02",
		"dataFinalEmissao=2026-01-02", "dataInicialVencimento=2026-02-03", "dataFinalVencimento=2026-02-03", "numeroDocumento=1",
		"marcadores=Fictional&marcadores=Demo", "orderBy=asc", "orderBy=desc"} {
		path := list + "?" + params
		compare(e.serviceToken, first, path, path, 1)
		calls := e.olist.callsOf(first)
		want, _ := url.ParseQuery(params)
		got, _ := url.ParseQuery(calls[len(calls)-1].query)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("read-through sent %v, want %v", got, want)
		}
	}
	compare(cred.Token, first, list, list+"?situacao=atrasadas", 1)
	calls := e.olist.callsOf(first)
	if calls[len(calls)-1].query != "situacao=atrasadas" {
		t.Fatalf("fixed overdue filter was sent as %q", calls[len(calls)-1].query)
	}
	compare(e.serviceToken, first, list, list, 0)
	compare(cred.Token, second, list, list+"?idContato=2", 0)
	e.assertError(g.getAs(cred.Token, first, list+"?situacao=pago"), http.StatusForbidden, "filter_not_allowed")
	e.assertError(g.getAs(cred.Token, second, list+"?idContato=1"), http.StatusForbidden, "filter_not_allowed")
	compare(e.serviceToken, first, list+"/999", list+"/999", 1)
}
