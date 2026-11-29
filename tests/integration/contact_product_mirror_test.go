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

func TestContactProductMirrorParity(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.contractContactsProducts = true
	first, second := companies[0], companies[1]
	fixed, err := e.creds.Create(t.Context(), admin.Actor{}, "contact product partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, fixed.Token)
	grants := []storage.OperationGrant{
		{AccountSlug: first, OperationID: replica.ListContacts, FixedFilters: map[string][]string{"idVendedor": {"1"}}},
		{AccountSlug: first, OperationID: replica.ListProducts, FixedFilters: map[string][]string{"idListaPreco": {"1"}}},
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
		{replicasync.JobKind(replica.Contacts), replica.Contacts.Name, "contacts", "nome", "Contact"},
		{replicasync.JobKind(replica.Products), replica.Products.Name, "products", "nome", "Product"},
	} {
		args := `{"accounts":["` + companies[0] + `","` + companies[1] + `"]}`
		query := func(tool, args string) mcpResponse {
			t.Helper()
			return parseMCP(t, sendMCP(t, g, e.serviceToken, "tools/call", tool, args))
		}
		before := query("search_"+test.tool, args)
		if before.IsError || !before.Data.Complete || len(before.Data.Accounts) != 2 || len(before.Data.Accounts[0].Rows) != 2 {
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
		for _, tool := range []string{"search_" + test.tool, "count_" + test.tool} {
			got := query(tool, args)
			if got.IsError || !got.Data.Complete || len(got.Data.Accounts) != 2 {
				t.Fatalf("%s after sync = %+v", tool, got)
			}
			for i, account := range got.Data.Accounts {
				if account.Account != companies[i] || !account.Complete {
					t.Fatalf("%s account %d = %+v", tool, i, account)
				}
				if strings.HasPrefix(tool, "count_") {
					if len(account.Rows) != 1 || account.Rows[0]["count"] != float64(2) {
						t.Fatalf("%s count = %+v", tool, account.Rows)
					}
				} else if len(account.Rows) != 2 || account.Rows[0][test.field] != test.label+" 1 of "+companies[i] || account.Rows[0]["id"] != float64(1) {
					t.Fatalf("%s returned mixed rows: %+v", tool, account.Rows)
				}
			}
		}
		singular := strings.TrimSuffix(test.tool, "s")
		for i, company := range companies[:2] {
			got := query("get_"+singular, `{"account":"`+company+`","id":1}`)
			if got.IsError || !got.Data.Complete || len(got.Data.Accounts) != 1 || len(got.Data.Accounts[0].Rows) != 1 ||
				got.Data.Accounts[0].Rows[0][test.field] != test.label+" 1 of "+companies[i] {
				t.Fatalf("get_%s after sync in %s = %+v", singular, company, got)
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
