//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olistfake"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/testsupport"
)

func TestLiveDocuments(t *testing.T) {
	contract, err := olistfake.LoadContract(testsupport.ContractPath(t))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, nil)
	account := companies[0]
	seed := olistfake.Seed{Access: rand.Text(), Refresh: rand.Text()}
	if err := json.Unmarshal([]byte(`{"Records":{"/notas/8":{"id":8},"/expedicao/3":{"id":3},"/expedicao/3/expedicao/9":{"id":9}},"Lists":{}}`), &seed); err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, seed.Access, seed.Refresh)
	now := time.Now()
	expiry := now.Add(24 * time.Hour)
	if err := e.store.SaveTokens(t.Context(), e.ids[account], []byte("00000000000000"), storage.Tokens{
		Access: seed.Access, Refresh: seed.Refresh, AccessExpiry: now.Add(4 * time.Hour), RefreshExpiry: &expiry, ObtainedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	fake, err := olistfake.NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var calls []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, olistfake.APIPath) {
			mu.Lock()
			calls = append(calls, r.URL.RequestURI())
			mu.Unlock()
		}
		fake.ServeHTTP(w, r)
	}))
	defer upstream.Close()
	e.config.APIURL = upstream.URL + olistfake.APIPath
	e.config.TokenURL = upstream.URL + olistfake.TokenPath
	g := e.start()
	defer g.stop()
	invoiceGrant := storage.ModuleGrant{Module: "invoices", Level: catalog.Read}
	invoiceOnly := e.writer([]string{account}, invoiceGrant)
	noDocuments := e.writer([]string{account}, storage.ModuleGrant{Module: "orders", Level: catalog.Read})

	for _, tc := range []struct {
		name, path, missing, field string
	}{
		{"invoice_xml", "/notas/8/xml", "/notas/99/xml", "xmlNfe"},
		{"invoice_link", "/notas/8/link", "/notas/99/link", "link"},
		{"invoice_proof", "/notas/8/comprovante", "/notas/99/comprovante", ""},
		{"shipment_group_labels", "/expedicao/3/etiquetas", "/expedicao/99/etiquetas", "urls"},
		{"shipment_labels", "/expedicao/3/expedicao/9/etiquetas", "/expedicao/3/expedicao/99/etiquetas", "urls"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 2 {
				res := g.get(account, tc.path)
				if res.status != http.StatusOK || res.header.Get("Cache-Control") != "no-store" {
					t.Fatalf("document status = %d", res.status)
				}
				if tc.field == "" {
					if res.header.Get("Content-Type") != "application/pdf" || res.header.Get("Content-Security-Policy") != "sandbox" || res.body == "" {
						t.Fatal("invoice proof media type, bytes or sandbox differs")
					}
					continue
				}
				var fields map[string]any
				if json.Unmarshal([]byte(res.body), &fields) != nil || fields["conta"] != account || fields[tc.field] == nil {
					t.Fatal("document fields or account differ")
				}
				if tc.name == "invoice_xml" && fields["xmlCancelamento"] == nil {
					t.Fatal("cancellation XML is absent")
				}
			}
			mu.Lock()
			count := strings.Count(strings.Join(calls, "\n")+"\n", olistfake.APIPath+tc.path+"\n")
			mu.Unlock()
			if count != 2 {
				t.Fatalf("two reads made %d upstream requests", count)
			}
			denied := g.getAs(noDocuments, account, tc.path)
			unknown := g.getAs(noDocuments, account, "/unknown-document")
			if denied.status != http.StatusNotFound || denied.body != unknown.body {
				t.Fatal("a denied document route differs from an unknown route")
			}
			e.assertError(g.get(account, tc.missing), http.StatusNotFound, "not_found")
		})
	}
	// A grant of one module reads only the documents of that module.
	if res := g.getAs(invoiceOnly, account, "/notas/8/xml"); res.status != http.StatusOK {
		t.Fatalf("granted invoice document = %d %s", res.status, res.body)
	}
	if res := g.getAs(invoiceOnly, account, "/expedicao/3/etiquetas"); res.status != http.StatusNotFound {
		t.Fatalf("ungranted shipment document = %d %s", res.status, res.body)
	}
}
