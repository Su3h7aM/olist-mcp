package olistfake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/testsupport"
)

func fixtureContract(t *testing.T) *Contract {
	t.Helper()
	contract, err := LoadContract(testsupport.ContractPath(t))
	if err != nil {
		t.Fatal(err)
	}
	return contract
}

func TestSeedRequired(t *testing.T) {
	if _, err := ReadSeed(t.TempDir() + "/missing.json"); err == nil {
		t.Fatal("read a missing seed")
	}
	if _, err := NewServer(&Contract{}, Seed{}); err == nil {
		t.Fatal("started without a seed")
	}
}

func TestFictionalDocumentFields(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{Access: "test-access", Refresh: "test-refresh", Records: map[string]object{
		"/notas/8":                 {"id": 8.0},
		"/expedicao/3":             {"id": 3.0},
		"/expedicao/3/expedicao/9": {"id": 9.0},
	}, Lists: map[string]map[int64]object{}}
	server, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path, missing, operation string
		body                     object
	}{
		{"/notas/8/link", "/notas/99/link", "ObterLinkNotaFiscalAction", object{"link": "https://example.invalid/sandbox/invoice.pdf"}},
		{"/notas/8/xml", "/notas/99/xml", "ObterXmlNotaFiscalAction", object{
			"xmlNfe":          "<NFe><infNFe>Fictional invoice</infNFe></NFe>",
			"xmlCancelamento": "<evento><infEvento>Fictional cancellation</infEvento></evento>",
		}},
		{"/expedicao/3/etiquetas", "/expedicao/99/etiquetas", "ObterEtiquetasAgrupamentoAction", object{"urls": []any{"https://example.invalid/sandbox/label.pdf"}}},
		{"/expedicao/3/expedicao/9/etiquetas", "/expedicao/3/expedicao/99/etiquetas", "ObterEtiquetasExpedicaoAgrupamentoAction", object{"urls": []any{"https://example.invalid/sandbox/label.pdf"}}},
	} {
		t.Run(test.operation, func(t *testing.T) {
			get := func(path string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodGet, APIPath+path, nil)
				req.Header.Set("Authorization", "Bearer "+seed.Access)
				res := httptest.NewRecorder()
				server.ServeHTTP(res, req)
				return res
			}
			res := get(test.path)
			body := decodeObject(res.Body.Bytes())
			if res.Code != http.StatusOK || res.Header().Get("Content-Type") != "application/json" || !reflect.DeepEqual(body, test.body) {
				t.Fatalf("unexpected response %d: %s", res.Code, res.Body)
			}
			validate, err := contract.validator(contract.operations[test.operation].response)
			if err != nil {
				t.Fatal(err)
			}
			if err := validate.Validate(body); err != nil {
				t.Fatal(err)
			}
			if res := get(test.missing); res.Code != http.StatusNotFound {
				t.Fatalf("missing owner returned %d", res.Code)
			}
		})
	}
}

func TestFakeContractHTTP(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{Access: "test-access", Refresh: "test-refresh", Records: map[string]object{
		"/notas/8": {"id": 8.0},
	}, Lists: map[string]map[int64]object{
		"/contatos": {1: {"id": 1.0, "nome": "Example"}, 2: {"id": 2.0, "nome": "Fictional Example"}},
	}}
	s, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+seed.Access)
		if path == TokenPath {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		} else {
			r.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d (%s)", method, path, w.Code, status, w.Body)
		}
		return w
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {seed.Refresh}}
	call("POST", TokenPath, form.Encode(), 200)
	call("POST", "/_sandbox/rate-limit", `{"count":1,"operation":"ListarContatosAction"}`, 204)
	call("GET", APIPath+"/contatos", "", 429)
	w := call("GET", APIPath+"/contatos?nome=example&offset=1&limit=1", "", 200)
	if w.Header().Get("X-RateLimit-Limit") != sandboxMinuteLimit {
		t.Fatal("successful read did not report the sandbox request limit")
	}
	if w.Body.String() != `{"itens":[{"id":1,"nome":"Example"}],"paginacao":{"limit":1,"offset":1,"total":2}}` {
		t.Fatalf("unexpected page: %s", w.Body)
	}
	for format, mime := range map[string]string{"pdf": "application/pdf", "html": "text/html", "png": "image/png"} {
		w := call("GET", APIPath+"/notas/8/comprovante?format="+format, "", 200)
		if w.Header().Get("Content-Type") != mime || w.Body.Len() == 0 {
			t.Fatal("wrong document response")
		}
	}
	call("GET", APIPath+"/notas/99/comprovante", "", 404)
	created := call("POST", APIPath+"/pedidos", `{"observacoes":"Fictional"}`, 200)
	if created.Header().Get("X-RateLimit-Limit") != sandboxMinuteLimit {
		t.Fatal("successful write did not report the sandbox request limit")
	}
	var row struct{ ID int64 }
	if err := json.Unmarshal(created.Body.Bytes(), &row); err != nil || row.ID <= 0 {
		t.Fatalf("create response: %s", created.Body)
	}
	path := fmt.Sprintf("%s/pedidos/%d", APIPath, row.ID)
	call("PUT", path+"/situacao", `{"situacao":"3"}`, 400)
	call("PUT", path+"/situacao", `{"situacao":3}`, 204)
	if w := call("GET", path, "", 200); !strings.Contains(w.Body.String(), `"situacao":3`) {
		t.Fatal("write did not update the record")
	}
	created = call("POST", APIPath+"/orcamentos", `{"observacao":"Fictional"}`, 200)
	if err := json.Unmarshal(created.Body.Bytes(), &row); err != nil || row.ID <= 0 {
		t.Fatalf("create response: %s", created.Body)
	}
	path = fmt.Sprintf("%s/orcamentos/%d", APIPath, row.ID)
	call("DELETE", path, "", 204)
	call("GET", path, "", 404)
	var calls []Call
	if w := call(http.MethodGet, "/_sandbox/calls", "", 200); json.Unmarshal(w.Body.Bytes(), &calls) != nil || len(calls) != 14 {
		t.Fatalf("unexpected call record count: %d", len(calls))
	}
}

func TestVerifiedDateWindowFilters(t *testing.T) {
	contract := fixtureContract(t)
	for _, test := range []struct {
		operation, lower, upper, field, other string
	}{
		{"ListarPedidosAction", "dataInicial", "dataFinal", "dataCriacao", "data"},
		{"ListarNotasFiscaisAction", "dataInicial", "dataFinal", "dataEmissao", "data"},
		{"ListarContasReceberAction", "dataInicialEmissao", "dataFinalEmissao", "data", "dataVencimento"},
		{"ListarContasPagarAction", "dataInicialVencimento", "dataFinalVencimento", "dataVencimento", "data"},
		{"ListarLancamentosCaixaAction", "dataInicial", "dataFinal", "data", "dataCriacao"},
		{"ListarOrdensCompraAction", "dataInicial", "dataFinal", "data", "dataCriacao"},
		{"ListarOrcamentosAction", "dataInicio", "dataFim", "data", "dataCriacao"},
		{"ListarOrdemServicoAction", "dataInicialEmissao", "dataFinalEmissao", "data", "dataCriacao"},
	} {
		t.Run(test.operation, func(t *testing.T) {
			op := contract.operations[test.operation]
			const day = "2026-11-30"
			rows := map[int64]object{
				1: {"id": 1, test.field: day, test.other: "2026-10-01"},
				2: {"id": 2, test.field: "2026-12-01", test.other: day},
				3: {"id": 3, test.other: day},
			}
			res := listResponse(op, rows, url.Values{test.lower: {day}, test.upper: {day}})
			items, _ := res.body.(object)["itens"].([]object)
			if len(items) != 1 || asID(items[0]["id"]) != 1 {
				t.Fatalf("window response: %v", res.body)
			}
		})
	}
}
