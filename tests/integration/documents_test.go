//go:build integration

package integration

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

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
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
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
	invoiceGrant := storage.ModuleGrant{Scope: catalog.Scope{Module: "invoices", Capability: catalog.Read}}
	invoiceOnly := e.writer([]string{account}, invoiceGrant)
	noDocuments := e.writer([]string{account}, storage.ModuleGrant{Scope: catalog.Scope{Module: "orders", Capability: catalog.Read}})

	const tool = "read_document"
	listing := listMCPSchemas(t, g, e.serviceToken)[tool]
	schema := describeMCPSchema(t, g, e.serviceToken, "tool", tool)
	validator, err := schema.Resolve(nil)
	if err != nil || !listing.Annotations.ReadOnlyHint || len(schema.OneOf) != len(catalog.Documents()) {
		t.Fatal("document discovery does not list every granted kind")
	}
	restricted := listMCPSchemas(t, g, invoiceOnly)[tool]
	if !slices.Equal(restricted.InputSchema.Properties["kind"].Enum, []any{"invoice_xml", "invoice_link", "invoice_proof"}) ||
		strings.Contains(restricted.Description, "shipment") || listMCPSchemas(t, g, noDocuments)[tool].Name != "" {
		t.Fatal("document listing exposed ungranted kinds")
	}

	for _, tc := range []struct {
		kind, path, missing, marker string
		owner, group                int
	}{
		{"invoice_xml", "/notas/8/xml", "/notas/99/xml", "xml", 8, 0},
		{"invoice_link", "/notas/8/link", "/notas/99/link", "link", 8, 0},
		{"invoice_proof", "/notas/8/comprovante", "/notas/99/comprovante", "application/pdf", 8, 0},
		{"shipment_group_labels", "/expedicao/3/etiquetas", "/expedicao/99/etiquetas", "urls", 3, 0},
		{"shipment_labels", "/expedicao/3/expedicao/9/etiquetas", "/expedicao/3/expedicao/99/etiquetas", "urls", 9, 3},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			args := map[string]any{"kind": tc.kind, "account": account, "owner_id": tc.owner}
			if tc.group != 0 {
				args["group_id"] = tc.group
			}
			if err := validator.Validate(args); err != nil || !strings.Contains(listing.Description, tc.kind) {
				t.Fatalf("discovery omitted the kind or rejected its arguments: %v", err)
			}
			call := func(token string) (sdk.CallToolResult, string) {
				res := sendMCP(t, g, token, "tools/call", tool, mcpArgumentJSON(t, args))
				var envelope struct{ Result sdk.CallToolResult }
				if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &envelope) != nil || len(envelope.Result.Content) != 1 {
					t.Fatal("invalid MCP document result")
				}
				return envelope.Result, res.body
			}
			for range 2 {
				httpResult := g.get(account, tc.path)
				if httpResult.status != http.StatusOK || httpResult.header.Get("Cache-Control") != "no-store" {
					t.Fatalf("HTTP document status = %d", httpResult.status)
				}
				mcpResult, _ := call(e.serviceToken)
				if mcpResult.IsError {
					t.Fatal("MCP refused a granted document")
				}
				if tc.kind == "invoice_proof" {
					resource, ok := mcpResult.Content[0].(*sdk.EmbeddedResource)
					if !ok || resource.Resource.MIMEType != tc.marker || !bytes.Equal(resource.Resource.Blob, []byte(httpResult.body)) ||
						httpResult.header.Get("Content-Security-Policy") != "sandbox" {
						t.Fatal("invoice proof media type, bytes or HTTP sandbox differs")
					}
				} else {
					text, ok := mcpResult.Content[0].(*sdk.TextContent)
					var mcpFields, httpFields map[string]any
					if !ok || json.Unmarshal([]byte(text.Text), &mcpFields) != nil || json.Unmarshal([]byte(httpResult.body), &httpFields) != nil {
						t.Fatal("document result is not JSON text")
					}
					httpField := tc.marker
					if tc.kind == "invoice_xml" {
						httpField = "xmlNfe"
						if mcpFields["cancellation_xml"] != httpFields["xmlCancelamento"] {
							t.Fatal("cancellation XML differs")
						}
					}
					if mcpFields["account"] != account || mcpFields[tc.marker] == nil || !reflect.DeepEqual(mcpFields[tc.marker], httpFields[httpField]) {
						t.Fatal("document text or account differs")
					}
				}
			}
			mu.Lock()
			count := strings.Count(strings.Join(calls, "\n")+"\n", olistfake.APIPath+tc.path+"\n")
			mu.Unlock()
			if count != 4 {
				t.Fatalf("two calls to each interface made %d upstream requests", count)
			}
			denied := g.getAs(noDocuments, account, tc.path)
			unknown := g.getAs(noDocuments, account, "/unknown-document")
			if denied.status != http.StatusNotFound || denied.body != unknown.body {
				t.Fatal("HTTP distinguishes a denied document route from an unknown route")
			}
			e.assertError(g.get(account, tc.missing), http.StatusNotFound, "not_found")
			args["owner_id"] = 99
			missing, missingBody := call(e.serviceToken)
			args["kind"] = "unknown_document"
			unknownKind, unknownBody := call(e.serviceToken)
			if !missing.IsError || !unknownKind.IsError || missingBody != unknownBody || !strings.Contains(missingBody, `"not_found"`) {
				t.Fatal("MCP missing owner and unknown kind did not give the same not-found result")
			}
			if tc.group != 0 || tc.kind == "shipment_group_labels" {
				args["kind"], args["owner_id"] = tc.kind, tc.owner
				_, deniedBody := call(invoiceOnly)
				if deniedBody != unknownBody {
					t.Fatal("MCP distinguished a denied document kind")
				}
			}
		})
	}
}
