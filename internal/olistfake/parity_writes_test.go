package olistfake

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestQuoteAndPurchaseOrderWrites(t *testing.T) {
	for _, tc := range []struct {
		name, path, create, update, status, markers, updateMarkers, deleteMarkers, deleteRecord string
		createBody, updateBody, statusBody                                                      string
		wantStatus                                                                              any
	}{
		{
			name: "quote", path: "/orcamentos", create: "CriarOrcamentoAction", update: "AtualizarOrcamentoAction",
			status: "AtualizarSituacaoOrcamentoAction", markers: "CriarMarcadoresOrcamentoAction",
			deleteMarkers: "ExcluirMarcadoresOrcamentoAction", deleteRecord: "ExcluirOrcamentoAction",
			createBody: `{"contato":{"id":7},"data":"2026-11-30","itens":[{"produto":{"id":8},"quantidade":2,"valorUnitario":"4.50"}]}`,
			updateBody: `{"contato":{"id":7},"data":"2026-11-30","itens":[{"produto":{"id":8},"quantidade":3,"valorUnitario":"4.50"}]}`,
			statusBody: `{"situacao":"Aprovado"}`, wantStatus: "Aprovado",
		},
		{
			name: "purchase order", path: "/ordem-compra", create: "CriarOrdemCompraAction", update: "AtualizarOrdemCompraAction",
			status: "AtualizarSituacaoOrdemCompraAction", markers: "CriarMarcadoresOrdemCompraAction",
			updateMarkers: "AtualizarMarcadoresOrdemCompraAction", deleteMarkers: "ExcluirMarcadoresOrdemCompraAction",
			createBody: `{"contato":{"id":7},"data":"2026-11-30","itens":[{"produto":{"id":8},"quantidade":2,"valor":4.5}]}`,
			updateBody: `{"observacoes":"Fictional change","desconto":1.5}`,
			statusBody: `{"situacao":3}`, wantStatus: 3.0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newParityFake(t)
			created := parityWrite(t, s, tc.create, tc.path, tc.createBody)
			id := asID(decodeObject(created)["id"])
			path := recordPath(tc.path, id)
			parityWrite(t, s, tc.update, path, tc.updateBody)
			parityWrite(t, s, tc.status, path+"/situacao", tc.statusBody)
			row, list := s.seed.Records[path], s.seed.Lists[tc.path][id]
			if id <= 0 || row["situacao"] != tc.wantStatus || list["situacao"] != tc.wantStatus {
				t.Fatalf("unexpected record or status for %s", tc.name)
			}
			if tc.name == "quote" && (row["valorTotal"] != 13.5 || list["valorTotal"] != "13.5") {
				t.Fatal("quote item update did not change detail and list totals")
			}
			if tc.name == "purchase order" && (row["observacoes"] != "Fictional change" || list["numero"] != row["numeroPedido"] || row["totalPedidoCompra"] != 7.5) {
				t.Fatal("purchase order detail and list do not reflect the update")
			}
			markerPath := path + "/marcadores"
			parityWrite(t, s, tc.markers, markerPath, `[{"descricao":"First"}]`)
			if rows := sortedRows(s.seed.Lists[markerPath], true); len(rows) != 1 || rows[0]["descricao"] != "First" {
				t.Fatal("marker creation did not add the requested marker")
			}
			if tc.updateMarkers != "" {
				parityWrite(t, s, tc.updateMarkers, markerPath, `[{"descricao":"Replacement"}]`)
				if rows := sortedRows(s.seed.Lists[markerPath], true); len(rows) != 1 || rows[0]["descricao"] != "Replacement" {
					t.Fatal("marker update did not replace the collection")
				}
			}
			parityWrite(t, s, tc.deleteMarkers, markerPath, "")
			if len(s.seed.Lists[markerPath]) != 0 {
				t.Fatal("marker deletion left a marker visible")
			}
			if tc.deleteRecord != "" {
				parityWrite(t, s, tc.deleteRecord, path, "")
				if s.seed.Records[path] != nil || s.seed.Lists[tc.path][id] != nil {
					t.Fatal("quote deletion left the record visible")
				}
			}
		})
	}
}

func TestInvoiceAndPurchaseStockWrites(t *testing.T) {
	s := newParityFake(t)
	product := s.create("/produtos", object{"sku": "FICTIONAL-8", "descricao": "Part"})
	stockPath := recordPath("/estoque", product)
	movement := parityWrite(t, s, "AtualizarProdutoEstoqueAction", stockPath, `{"tipo":"E","quantidade":10,"precoUnitario":4,"deposito":{"id":1}}`)
	invoice := s.create("/notas", object{"tipo": "S", "itens": []object{{"idProduto": product, "quantidade": 2}}})
	invoicePath := recordPath("/notas", invoice)
	purchase := s.create("/ordem-compra", object{"itens": []object{{"produto": object{"id": product}, "quantidade": 3, "valor": 10}}})
	purchasePath := recordPath("/ordem-compra", purchase)
	for _, step := range []struct {
		op, path, body string
		balance        float64
	}{
		{"LancarEstoqueNotaFiscalAction", invoicePath + "/lancar-estoque", "", 8},
		{"EstornarEstoqueNotaFiscalAction", invoicePath + "/estornar-estoque", "", 10},
		{"LancarEstoqueOrdemCompraAction", purchasePath + "/lancar-estoque", `{"deposito":{"id":1}}`, 13},
	} {
		parityWrite(t, s, step.op, step.path, step.body)
		if amount(s.seed.Records[stockPath]["saldo"]) != step.balance || amount(s.seed.Lists["/estoque"][product]["saldo"]) != step.balance {
			t.Fatalf("%s did not set detail and list balances to %v", step.op, step.balance)
		}
	}
	if id := asID(decodeObject(movement)["idLancamento"]); id <= 0 || s.seed.Lists[stockPath+"/logs-movimentacao"][id] == nil {
		t.Fatal("stock response ID does not identify the recorded movement")
	}
	deposits := objectRows(s.seed.Records[stockPath]["depositos"])
	if len(deposits) != 1 || amount(deposits[0]["saldo"]) != 13 {
		t.Fatal("purchase posting did not credit the requested deposit")
	}
}

func newParityFake(t *testing.T) *Server {
	t.Helper()
	s, err := NewServer(fixtureContract(t), Seed{Access: "test-access", Refresh: "test-refresh", Records: map[string]object{}, Lists: map[string]map[int64]object{}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func parityWrite(t *testing.T, s *Server, operation, path, body string) json.RawMessage {
	t.Helper()
	op := s.contract.operations[operation]
	req := httptest.NewRequest(op.Method, APIPath+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+s.seed.Access)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res := httptest.NewRecorder()
	s.ServeHTTP(res, req)
	if res.Code != op.status || res.Code >= http.StatusBadRequest {
		t.Fatalf("%s returned HTTP %d: %s", operation, res.Code, res.Body.String())
	}
	return res.Body.Bytes()
}
