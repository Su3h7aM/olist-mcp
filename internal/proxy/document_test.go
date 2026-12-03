package proxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

const documentURL = "/v1/notas/7/comprovante?contas=empresa_01"

func TestInvoiceDocument(t *testing.T) {
	for _, tc := range []struct{ format, layout, media, body string }{
		{"pdf", "S", "application/pdf", "%PDF-1.7\x00"},
		{"html", "E", "text/html; charset=utf-8", "<p>Invoice</p>"},
		{"png", "P", "image/png", "\x89PNG\r\n\x1a\n"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			h := newHarness(reply{status: http.StatusOK, body: tc.body, headers: []string{"Content-Type", tc.media}})
			var reports []Report
			h.options.Report = func(_ context.Context, report Report) { reports = append(reports, report) }
			handler := h.handler(t)
			for range 2 {
				w := get(t, handler, documentURL+"&format="+tc.format+"&layout="+tc.layout)
				if w.Code != http.StatusOK || w.Header().Get("Content-Type") != tc.media || w.Body.String() != tc.body {
					t.Fatalf("response: %d %v %q", w.Code, w.Header(), w.Body.String())
				}
				if w.Header().Get("Content-Security-Policy") != "sandbox" {
					t.Fatal("document has no sandbox policy")
				}
			}
			if h.upstream.calls() != 2 || len(reports) != 2 {
				t.Fatalf("upstream calls = %d, reports = %d", h.upstream.calls(), len(reports))
			}
			for i, req := range h.upstream.requests {
				if req.URL.Path != "/public-api/v3/notas/7/comprovante" || req.URL.RawQuery != "format="+tc.format+"&layout="+tc.layout {
					t.Errorf("upstream URL = %s", req.URL)
				}
				if reports[i].OperationID != catalog.InvoiceDocument || reports[i].Status != http.StatusOK || reports[i].Attempts != 1 {
					t.Errorf("report = %+v", reports[i])
				}
			}
		})
	}
}

func TestInvoiceDocumentRefusals(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply reply
		want  failure
	}{
		{"oversized", reply{status: 200, headers: []string{"Content-Type", "application/pdf"}, body: strings.Repeat("x", 1025)}, errTooLarge},
		{"disallowed type", reply{status: 200, headers: []string{"Content-Type", "image/svg+xml"}, body: "<svg/>"}, errBadResponse},
		{"partial", reply{status: 206, headers: []string{"Content-Type", "application/pdf"}, body: "%PDF"}, errBadResponse},
		{"timeout", reply{hang: true}, errTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newHarness(tc.reply)
				h.client.Timeout = time.Millisecond
				h.options.Retry.Attempts = 1
				assertError(t, get(t, h.handler(t), documentURL), tc.want)
			})
		})
	}
}

func TestInvoiceDocumentRequiresInvoiceReadGrant(t *testing.T) {
	h := newHarness()
	cred := &policy.Credential{ID: "other-reader", Accounts: map[string]map[string]policy.ModuleGrant{
		"empresa_01": {"orders": {Level: catalog.Delete}},
	}}
	r := httptest.NewRequest(http.MethodGet, documentURL, nil)
	r = r.WithContext(WithCredential(r.Context(), cred))
	assertError(t, serve(t, h.handler(t), r), errRouteNotAllowed)
	if h.upstream.calls() != 0 {
		t.Fatal("denied request reached Olist")
	}
}

func TestInvoiceDocumentAppliesRouteFilter(t *testing.T) {
	h := newHarness(reply{status: http.StatusOK, body: "%PDF", headers: []string{"Content-Type", "application/pdf"}})
	cred := &policy.Credential{ID: "invoice-reader", Accounts: map[string]map[string]policy.ModuleGrant{
		"empresa_01": {"invoices": {Level: catalog.Read, Filters: map[string]map[string][]string{catalog.InvoiceDocument: {"format": {"pdf"}}}}},
	}}
	handler := h.handler(t)
	request := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, documentURL+query, nil)
		return serve(t, handler, r.WithContext(WithCredential(r.Context(), cred)))
	}
	assertError(t, request("&format=html"), errFilterOverride)
	if res := request("&layout=S"); res.Code != http.StatusOK || h.upstream.calls() != 1 || h.upstream.requests[0].URL.RawQuery != "format=pdf&layout=S" {
		t.Fatalf("response status %d, upstream calls %d", res.Code, h.upstream.calls())
	}
}

func TestInvoiceDocumentExcludedFromAuthorizedJSONReads(t *testing.T) {
	h := newHarness()
	handler, err := New(h.complete(t))
	if err != nil {
		t.Fatal(err)
	}
	response, failure := handler.ReadAuthorized(t.Context(), defaultTestCredential, "account", catalog.InvoiceDocument, 7, nil, &Report{})
	if response != nil || failure == nil || h.upstream.calls() != 0 {
		t.Fatalf("JSON read returned %v, %v after %d Olist calls", response, failure, h.upstream.calls())
	}
}

func TestJSONDocumentRefusals(t *testing.T) {
	for _, tc := range []struct{ path, media, body string }{
		{"/notas/7/link", "text/html", `<p>Login</p>`},
		{"/notas/7/link", "application/json", `{"link":null}`},
		{"/notas/7/xml", "application/json", `{"xmlNfe":42}`},
		{"/expedicao/3/etiquetas", "application/json", `{"urls":[null]}`},
	} {
		h := newHarness(reply{status: http.StatusOK, body: tc.body, headers: []string{"Content-Type", tc.media}})
		assertError(t, get(t, h.handler(t), PathPrefix+strings.TrimPrefix(tc.path, "/")+"?contas=empresa_01"), errBadResponse)
	}
}
