//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestContactProductMirrorParity(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.contractContactsProducts = true
	first, second := companies[0], companies[1]
	fixed, err := e.creds.Create(t.Context(), admin.Actor{}, "contact product partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, fixed.Token)
	grants := []storage.ModuleGrant{
		filteredGrant(first, replica.ListContacts, map[string][]string{"idVendedor": {"1"}}),
		filteredGrant(first, replica.ListProducts, map[string][]string{"idListaPreco": {"1"}}),
	}
	if err := e.creds.SetPermissions(t.Context(), admin.Actor{}, fixed.Credential.ID, []string{first}, grants); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	for _, test := range []struct {
		path                         string
		bodyFilters, upstreamFilters []string
	}{
		{"/contatos", []string{"situacao=A", "situacao=B", "situacao=I", "situacao=E", "idVendedor=1", "idVendedor=2&situacao=I&limit=1"},
			[]string{"nome=Contact", "codigo=C-1", "cpfCnpj=00000000000", "celular=00000000000", "email=demo%40example.test", "dataCriacao=2026-01-01+10%3A00%3A00", "dataAtualizacao=2026-01-01+10%3A00%3A00", "orderBy=asc", "orderBy=desc"}},
		{"/produtos", []string{"situacao=A", "situacao=I", "situacao=E", "situacao=I&limit=1"},
			[]string{"nome=Product", "codigo=SKU-1", "gtin=123456", "dataCriacao=2026-01-01+10%3A00%3A00", "dataAlteracao=2026-01-01+10%3A00%3A00", "idListaPreco=1"}},
	} {
		compare := mirrorParity(t, e, g, test.path, mockolist.ServeContactsProducts)
		for _, account := range []string{first, second} {
			for _, path := range []string{test.path, test.path + "/1"} {
				compare(e.serviceToken, account, path, path, 1)
				compare(e.serviceToken, account, path, path, 0)
			}
		}
		for _, query := range append([]string{"limit=1", "offset=1", "limit=1&offset=1", "limit=1&offset=99"}, test.bodyFilters...) {
			path := test.path + "?" + query
			compare(e.serviceToken, first, path, path, 0)
		}
		for _, query := range test.upstreamFilters {
			path := test.path + "?" + query
			compare(e.serviceToken, first, path, path, 1)
			calls := e.olist.callsOf(first)
			want, _ := url.ParseQuery(query)
			got, _ := url.ParseQuery(calls[len(calls)-1].query)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("read-through sent %v, want %v", got, want)
			}
		}
		compare(e.serviceToken, first, test.path+"/999", test.path+"/999", 1)
		before := e.olist.callCount()
		page := g.get(second+","+first, test.path+"?limit=2&offset=1")
		var result struct {
			Itens []struct {
				ID    int
				Conta string
			}
			Paginacao struct{ Total int }
		}
		if page.status != http.StatusOK || json.Unmarshal([]byte(page.body), &result) != nil || len(result.Itens) != 2 ||
			result.Itens[0].Conta != first || result.Itens[0].ID != 2 || result.Itens[1].Conta != second || result.Itens[1].ID != 1 ||
			result.Paginacao.Total != 4 || e.olist.callCount() != before {
			t.Fatalf("%s returned a mixed account page: %d %s", test.path, page.status, page.body)
		}
	}
	mirrorParity(t, e, g, "/contatos", mockolist.ServeContactsProducts)(fixed.Token, first, "/contatos", "/contatos?idVendedor=1", 0)
	mirrorParity(t, e, g, "/produtos", mockolist.ServeContactsProducts)(fixed.Token, first, "/produtos", "/produtos?idListaPreco=1", 1)
	calls := e.olist.callsOf(first)
	if calls[len(calls)-1].query != "idListaPreco=1" {
		t.Fatalf("product list did not forward the fixed filter: %+v", calls[len(calls)-1].query)
	}
	e.assertError(g.getAs(fixed.Token, first, "/contatos?idVendedor=2"), http.StatusForbidden, "filter_not_allowed")
	if got := e.logs.entries(t, "replica read failed"); len(got) != 0 {
		t.Fatalf("replica misses logged as failures: %v", got)
	}
}

func TestContactProductMCPCoverage(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	e.olist.contractContactsProducts = true
	g := e.start()
	g.authorize(companies[0], companies[1])
	for _, test := range []struct {
		kind, resource, tool, field, label string
	}{
		{replicasync.JobKind(replica.Contacts), replica.Contacts.Name, "contacts", "name", "Contact"},
		{replicasync.JobKind(replica.Products), replica.Products.Name, "products", "description", "Product"},
	} {
		args := fmt.Sprintf(`{"entity":%q,"accounts":[%q,%q],"fields":[%q]}`, test.tool, companies[0], companies[1], test.field)
		before := readMCP(t, g, e.serviceToken, args)
		if before.Error == nil || before.Error.Code != "data_not_ready" || len(before.Rows) != 0 {
			t.Fatalf("%s before sync = %+v", test.tool, before)
		}
		queue := jobs.NewQueue(e.pool)
		for _, company := range companies[:2] {
			if _, err := queue.Enqueue(t.Context(), jobs.Request{Kind: test.kind, IdempotencyKey: test.kind, AccountID: e.ids[company]}); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		for {
			var loaded int
			err := e.pool.QueryRow(ctx, `SELECT count(*) FROM replica_coverage WHERE resource=$1 AND initial_load_done`, test.resource).Scan(&loaded)
			if err != nil {
				cancel()
				t.Fatalf("waiting for %s coverage: %v", test.tool, err)
			}
			if loaded == 2 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		list := readMCP(t, g, e.serviceToken, args)
		count := readMCP(t, g, e.serviceToken, fmt.Sprintf(`{"entity":%q,"accounts":[%q,%q],"count":true}`, test.tool, companies[0], companies[1]))
		if list.Error != nil || len(list.Rows) != 4 || count.Error != nil || len(count.Rows) != 2 {
			t.Fatalf("%s after sync: list = %+v, count = %+v", test.tool, list, count)
		}
		for _, row := range count.Rows {
			if !strings.Contains(string(row.Data), `"count":2`) {
				t.Fatalf("wrong count: %s", row.Data)
			}
		}
		for _, company := range companies[:2] {
			found := false
			for _, row := range list.Rows {
				if row.Account == company && strings.Contains(string(row.Data), test.label+" 1 of "+company) {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s missing %s in %+v", test.tool, company, list)
			}
			got := readMCP(t, g, e.serviceToken, fmt.Sprintf(`{"entity":%q,"accounts":[%q],"id":1,"fields":[%q]}`, test.tool, company, test.field))
			if got.Error != nil || len(got.Rows) != 1 || !strings.Contains(string(got.Rows[0].Data), test.label+" 1 of "+company) {
				t.Fatalf("%s detail in %s = %+v", test.tool, company, got)
			}
		}
		view, err := admin.NewSync(e.store).Status(t.Context(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, account := range view[:2] {
			current := false
			for _, resource := range account.Resources {
				if resource.Resource == test.resource {
					current = resource.State == admin.SyncCurrent
				}
			}
			if !current {
				t.Fatalf("Sync page data for %s in %s = %+v", test.resource, account.Account.Slug, account.Resources)
			}
		}
	}
}

func TestMirrorLogsReplicaReadFailureBeforeFallback(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.contractContactsProducts = true
	g := e.start()
	company := companies[0]
	g.authorize(company)
	g.get(company, "/contatos")
	if _, err := e.pool.Exec(t.Context(), `ALTER TABLE replica.contacts_scan RENAME TO fake_private_database_error`); err != nil {
		t.Fatal(err)
	}
	// Hold up Olist so that the warning must be observable before the answer.
	for len(e.olist.arrived) > 0 {
		<-e.olist.arrived
	}
	release := make(chan struct{})
	e.olist.script(company, fault{hang: true, release: release})
	done := make(chan response, 1)
	go func() { done <- g.get(company, "/contatos?situacao=B") }()
	var lines []map[string]any
	select {
	case <-e.olist.arrived:
		lines = e.logs.entries(t, "replica read failed")
	case <-time.After(wait):
	}
	close(release)
	got := <-done
	if got.status != http.StatusOK || len(lines) != 1 || lines[0]["request_id"] != got.header.Get("X-Request-Id") || lines[0]["level"] != "WARN" {
		t.Fatalf("fallback returned HTTP %d and warning lines %v", got.status, lines)
	}
	log := e.logs.String()
	for _, secret := range []string{"situacao=B", "contato_scan", "fake_private_database_error", "Contact 1 of " + company, e.serviceToken} {
		if strings.Contains(log, secret) {
			t.Error("replica failure log holds request or database data")
		}
	}
}
