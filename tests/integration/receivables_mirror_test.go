//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/tests/mockolist"
)

func TestReceivablesMirrorParity(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.mu.Lock()
	e.olist.contractReceivables = true
	e.olist.mu.Unlock()
	first, second := companies[0], companies[1]
	cred, err := e.creds.Create(t.Context(), admin.Actor{}, "collections partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, cred.Token)
	grants := []storage.ModuleGrant{
		filteredGrant(first, replica.ListReceivables, map[string][]string{"situacao": {"atrasadas"}}),
		filteredGrant(second, replica.ListReceivables, map[string][]string{"situacao": {"pago"}}),
	}
	if err := e.creds.SetPermissions(t.Context(), admin.Actor{}, cred.Credential.ID, []string{first, second}, grants); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	const list = "/contas-receber"
	const detail = list + "/1"
	const markers = detail + "/marcadores"
	compare := mirrorParity(t, e, g, list, mockolist.ServeReceivables)
	for _, account := range []string{first, second} {
		for _, path := range []string{list, detail, markers} {
			compare(e.serviceToken, account, path, path, 1)
			compare(e.serviceToken, account, path, path, 0)
		}
	}
	for _, params := range []string{"limit=1", "offset=1", "limit=1&offset=1", "offset=99", "situacao=aberto", "situacao=pago",
		"situacao=parcial", "situacao=cancelada", "situacao=prevista", "situacao=emissao", "limit=1&offset=1&situacao=aberto"} {
		path := list + "?" + params
		compare(e.serviceToken, first, path, path, 0)
	}
	for _, params := range []string{"nomeCliente=Fictional", "cpfCnpj=00000000000", "situacao=atrasadas", "dataInicialEmissao=2026-01-02",
		"dataFinalEmissao=2026-01-02", "dataInicialVencimento=2026-02-03", "dataFinalVencimento=2026-02-03", "numeroDocumento=F1",
		"numeroBanco=1", "idNota=1", "idVenda=1", "marcadores=Fictional&marcadores=Demo", "dataAtualizacao=2026-01-03+10%3A00%3A00", "orderBy=asc"} {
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
	compare(cred.Token, first, list, list+"?situacao=atrasadas", 1)
	calls := e.olist.callsOf(first)
	if calls[len(calls)-1].query != "situacao=atrasadas" {
		t.Fatalf("fixed overdue filter was sent as %q", calls[len(calls)-1].query)
	}
	compare(cred.Token, second, list, list+"?situacao=pago", 0)
	before := e.olist.callCount()
	e.assertError(g.getAs(cred.Token, first, list+"?situacao=pago"), http.StatusForbidden, "filter_not_allowed")
	compare(cred.Token, first, detail, detail, 0)
	e.assertError(g.getAs(cred.Token, first, "/contas-pagar/1"), http.StatusForbidden, "operation_not_allowed")
	got := g.get(second+","+first, list+"?limit=2&offset=1")
	var merged struct {
		Itens []struct {
			ID    int
			Conta string
		}
		Paginacao struct{ Total int }
	}
	if got.status != http.StatusOK || json.Unmarshal([]byte(got.body), &merged) != nil || len(merged.Itens) != 2 ||
		merged.Itens[0].Conta != first || merged.Itens[0].ID != 2 || merged.Itens[1].Conta != second || merged.Itens[1].ID != 1 || merged.Paginacao.Total != 4 || e.olist.callCount() != before {
		t.Fatalf("combined replica page returned %d %s", got.status, got.body)
	}
	compare(e.serviceToken, first, list+"/999", list+"/999", 1)
	queue := jobs.NewQueue(e.pool)
	if _, err := queue.Enqueue(t.Context(), jobs.Request{Kind: replicasync.JobKind(replica.Receivables), IdempotencyKey: replicasync.JobKind(replica.Receivables), AccountID: e.ids[first]}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	syncStatus := admin.NewSync(e.store)
	for {
		status, err := syncStatus.Status(ctx, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, resource := range status[0].Resources {
			if resource.Resource == replica.Receivables.Name && resource.State == admin.SyncCurrent {
				compare(e.serviceToken, first, list+"/2", list+"/2", 0)
				_, session := e.operator()
				_, row := syncDetail(t, g, session, first, replica.Receivables)
				if !strings.Contains(row, ">"+replica.Receivables.Label+"<") || !strings.Contains(row, ">Current<") {
					t.Fatalf("Sync page did not show current receivables for %s: %s", first, row)
				}
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
}
