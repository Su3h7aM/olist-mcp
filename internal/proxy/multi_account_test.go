package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/writes"
)

type multiAccounts struct{}

func (multiAccounts) BySlug(_ context.Context, slug string) (accounts.Account, error) {
	return accounts.Account{ID: slug, Slug: slug, Status: accounts.StatusActive}, nil
}

type multiTokens struct{}

func (multiTokens) Token(_ context.Context, id string) (string, error) {
	return "test-token-" + id, nil
}
func (multiTokens) Rejected(context.Context, string, string) error { return nil }

type multiTransport struct {
	requests []*http.Request
	fail     string
	unpaged  bool
}

func (m *multiTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	m.requests = append(m.requests, r)
	account := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer test-token-")
	status := http.StatusOK
	var body []byte
	if account == m.fail {
		status = http.StatusInternalServerError
		body = []byte(`{"erro":"falhou"}`)
	} else if strings.HasSuffix(r.URL.Path, "/pedidos/7") {
		body = []byte(`{"id":7,"situacao":"aberto"}`)
	} else if m.unpaged {
		body, _ = json.Marshal([]map[string]any{{"id": 1, "nome": "Árvore", "filhas": []any{}}})
	} else {
		query := r.URL.Query()
		limit, _ := strconv.Atoi(query.Get("limit"))
		offset, _ := strconv.Atoi(query.Get("offset"))
		all := []map[string]any{{"id": account + "-1", "descrição": "ação", "valor": 12.5}, {"id": account + "-2", "descrição": "ação", "valor": 12.5}, {"id": account + "-3", "descrição": "ação", "valor": 12.5}}
		start := min(offset, len(all))
		end := min(start+limit, len(all))
		body, _ = json.Marshal(map[string]any{"itens": all[start:end], "paginacao": map[string]int{"limit": limit, "offset": offset, "total": len(all)}})
	}
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(body))), Request: r}, nil
}

func multiCredential(names ...string) *policy.Credential {
	c := &policy.Credential{ID: "multi", Accounts: map[string]map[string]policy.ModuleGrant{}}
	for _, name := range names {
		c.Accounts[name] = map[string]policy.ModuleGrant{"orders": {Level: catalog.Read}, "receivables": {Level: catalog.Read}, "deposits": {Level: catalog.Read}, "categories": {Level: catalog.Read}}
	}
	return c
}
func multiHandler(t *testing.T, transport *multiTransport, report *Report) http.Handler {
	t.Helper()
	h := newHarness()
	h.client.Transport = transport
	options := h.complete(t)
	options.Accounts = multiAccounts{}
	options.Tokens = multiTokens{}
	options.Retry.Attempts = 1
	options.Report = func(_ context.Context, r Report) { *report = r }
	handler, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	return handler
}
func multiRequest(t *testing.T, handler http.Handler, credential *policy.Credential, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	r = r.WithContext(WithCredential(r.Context(), credential))
	return serve(t, handler, r)
}

func TestMultiAccountPagination(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		ids         []string
	}{
		{"span", "limit=4&offset=0", []string{"a-1", "a-2", "a-3", "b-1"}},
		{"middle", "limit=3&offset=2", []string{"a-3", "b-1", "b-2"}},
		{"second", "limit=2&offset=4", []string{"b-2", "b-3"}},
		{"past end", "limit=2&offset=8", []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &multiTransport{}
			var report Report
			cred := multiCredential("b", "a", "c")
			cred.Accounts["c"] = map[string]policy.ModuleGrant{"receivables": {Level: catalog.Read}}
			w := multiRequest(t, multiHandler(t, transport, &report), cred, http.MethodGet, "/v1/pedidos?"+tc.query)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			var result struct {
				Items []map[string]any `json:"itens"`
				Page  struct {
					Total int `json:"total"`
				} `json:"paginacao"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(result.Items))
			for _, item := range result.Items {
				id := item["id"].(string)
				got = append(got, id)
				if item["conta"] != id[:1] || item["descrição"] != "ação" || item["valor"] != 12.5 {
					t.Errorf("item = %v", item)
				}
			}
			if !reflect.DeepEqual(got, tc.ids) || result.Page.Total != 6 || result.Items == nil {
				t.Errorf("items %v, page %+v", got, result.Page)
			}
			if len(transport.requests) != 2 {
				t.Fatalf("requests = %d", len(transport.requests))
			}
			for i, want := range []string{"a", "b"} {
				if got := transport.requests[i].Header.Get("Authorization"); got != "Bearer test-token-"+want {
					t.Errorf("account %d = %s", i, got)
				}
			}
		})
	}
}

func TestMultiAccountSubsetAndFilters(t *testing.T) {
	transport := &multiTransport{}
	var report Report
	cred := multiCredential("a", "b", "c")
	for _, name := range []string{"a", "b"} {
		cred.Accounts[name]["receivables"] = policy.ModuleGrant{Level: catalog.Read, Filters: map[string]map[string][]string{"ListarContasReceberAction": {"situacao": {"atrasadas"}}}}
	}
	w := multiRequest(t, multiHandler(t, transport, &report), cred, http.MethodGet, "/v1/contas-receber?contas=b,a&limit=2")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if len(transport.requests) != 2 {
		t.Fatalf("requests = %d", len(transport.requests))
	}
	for _, r := range transport.requests {
		q, _ := url.ParseQuery(r.URL.RawQuery)
		if q.Get("situacao") != "atrasadas" || q.Has("contas") {
			t.Errorf("query = %v", q)
		}
	}
	want := map[string][]string{"a.situacao": {"atrasadas"}, "b.situacao": {"atrasadas"}}
	if !reflect.DeepEqual(report.FixedFilters, want) {
		t.Errorf("filters = %v", report.FixedFilters)
	}
}

func TestMultiAccountUnpagedAndFailure(t *testing.T) {
	t.Run("unpaged collection", func(t *testing.T) {
		transport := &multiTransport{unpaged: true}
		var report Report
		w := multiRequest(t, multiHandler(t, transport, &report), multiCredential("a", "b"), http.MethodGet, "/v1/depositos")
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		var items []map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &items); err != nil {
			t.Fatal(err)
		}
		if len(items) != 2 || items[0]["conta"] != "a" || items[1]["conta"] != "b" || items[0]["nome"] != "Árvore" {
			t.Fatalf("items %v", items)
		}
	})
	t.Run("category tree", func(t *testing.T) {
		transport := &multiTransport{unpaged: true}
		var report Report
		w := multiRequest(t, multiHandler(t, transport, &report), multiCredential("a", "b"), http.MethodGet, "/v1/categorias/todas")
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
		var items []map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &items); err != nil {
			t.Fatal(err)
		}
		if len(items) != 2 || items[0]["conta"] != "a" || items[1]["conta"] != "b" {
			t.Fatalf("items %v", items)
		}
	})
	t.Run("upstream failure", func(t *testing.T) {
		transport := &multiTransport{fail: "b"}
		var report Report
		w := multiRequest(t, multiHandler(t, transport, &report), multiCredential("a", "b"), http.MethodGet, "/v1/pedidos?limit=2")
		if w.Code < 400 || strings.Contains(w.Body.String(), "a-1") || strings.Contains(w.Body.String(), "itens") {
			t.Fatalf("status %d: %s", w.Code, w.Body)
		}
	})
}

func TestSingleAccountAuthorization(t *testing.T) {
	for _, tc := range []struct{ method, path string }{{"GET", "/pedidos/7"}, {"POST", "/orcamentos"}, {"PUT", "/orcamentos/7"}, {"DELETE", "/orcamentos/7"}} {
		t.Run(fmt.Sprintf("%s %s", tc.method, tc.path), func(t *testing.T) {
			op, ok := catalog.Find(tc.method, tc.path)
			if !ok {
				t.Fatal("route unavailable")
			}
			module := op.Scope().Module
			cred := &policy.Credential{ID: "single", Accounts: map[string]map[string]policy.ModuleGrant{}}
			for _, name := range []string{"a", "b"} {
				cred.Accounts[name] = map[string]policy.ModuleGrant{module: {Level: op.Scope().Capability}}
			}
			for _, check := range []struct {
				accounts []string
				want     error
			}{{nil, policy.AccountCount}, {[]string{"a", "b"}, policy.AccountCount}, {[]string{"a"}, nil}} {
				selections, err := policy.Authorize(cred, policy.Request{OperationID: op.ID, Accounts: check.accounts})
				if err != check.want {
					t.Errorf("accounts %v: %v", check.accounts, err)
				}
				if err == nil && (len(selections) != 1 || selections[0].Account != "a") {
					t.Errorf("selections %v", selections)
				}
			}
			delete(cred.Accounts, "b")
			if _, err := policy.Authorize(cred, policy.Request{OperationID: op.ID}); err != nil {
				t.Errorf("one grant: %v", err)
			}
			delete(cred.Accounts, "a")
			if _, err := policy.Authorize(cred, policy.Request{OperationID: op.ID}); err != policy.DeniedOperation {
				t.Errorf("no grants: %v", err)
			}
		})
	}
}

func TestSingleAccountHTTPRefusals(t *testing.T) {
	for _, tc := range []struct{ method, path string }{{"GET", "/pedidos/7"}, {"POST", "/orcamentos"}, {"PUT", "/orcamentos/7"}, {"DELETE", "/orcamentos/7"}} {
		t.Run(tc.method, func(t *testing.T) {
			op, ok := catalog.Find(tc.method, tc.path)
			if !ok {
				t.Fatal("missing route")
			}
			cred := &policy.Credential{ID: "single", Accounts: map[string]map[string]policy.ModuleGrant{}}
			for _, name := range []string{"a", "b"} {
				cred.Accounts[name] = map[string]policy.ModuleGrant{op.Scope().Module: {Level: op.Scope().Capability}}
			}
			h := newHarness()
			options := h.complete(t)
			options.Accounts = multiAccounts{}
			options.Tokens = multiTokens{}
			options.WriteLog = writes.NewLog(nil)
			handler, err := New(options)
			if err != nil {
				t.Fatal(err)
			}
			for _, suffix := range []string{"", "?contas=a,b"} {
				assertError(t, multiRequest(t, handler, cred, tc.method, "/v1"+tc.path+suffix), errAccountCount)
			}
			cred.Accounts = nil
			assertError(t, multiRequest(t, handler, cred, tc.method, "/v1"+tc.path), errOperationDenied)
		})
	}
}

func TestSingleGrantedAccountDetail(t *testing.T) {
	transport := &multiTransport{}
	var report Report
	w := multiRequest(t, multiHandler(t, transport, &report), multiCredential("a"), http.MethodGet, "/v1/pedidos/7")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["conta"] != "a" || body["situacao"] != "aberto" || body["id"] != float64(7) {
		t.Fatalf("body %v", body)
	}
}
