package olistfake

import (
	"net/http"
	"testing"
)

func TestCostChangesKeepOtherHistory(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{
		Access: "test-access", Refresh: "test-refresh",
		Records: map[string]object{"/produtos/8": {"id": 8}},
		Lists:   map[string]map[int64]object{},
	}
	server, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	const path = "/produtos/8/custos"
	created := server.mutate(path, contract.operations["IncluirProdutoCustoAction"], []any{
		object{"precoCusto": 10.0, "custoMedio": 10.0},
		object{"precoCusto": 12.0, "custoMedio": 11.0},
	})
	if created.status != http.StatusCreated {
		t.Fatal(created.status)
	}
	rows := objectRows(created.body)
	if len(rows) != 2 {
		t.Fatal("the write did not return both new costs")
	}
	id := asID(rows[0]["id"])
	updated := server.mutate(path, contract.operations["AtualizarProdutoCustoAction"], []any{
		object{"id": id, "precoCusto": 15.0},
	})
	if updated.status != http.StatusOK || seed.Lists[path][id]["precoCusto"] != 15.0 || len(seed.Lists[path]) != 2 {
		t.Fatal("the update did not change only the selected cost")
	}
	deleted := server.mutate(recordPath(path, id), contract.operations["ExcluirProdutoCustoAction"], nil)
	if deleted.status != http.StatusNoContent || seed.Lists[path][id] != nil || len(seed.Lists[path]) != 1 {
		t.Fatal("the delete did not remove only the selected cost")
	}
}

func TestStatementMovementTransitions(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{
		Access: "test-access", Refresh: "test-refresh",
		Records: map[string]object{}, Lists: map[string]map[int64]object{},
	}
	server, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	statementID := server.create("/extratos-bancarios", object{"idConta": 1})
	statementPath := recordPath("/extratos-bancarios", statementID)
	statement := seed.Records[statementPath]
	movements := objectRows(statement["movimentacoes"])
	if len(movements) != 1 {
		t.Fatal("the import did not create a movement")
	}
	path := recordPath(statementPath+"/movimentacoes", asID(movements[0]["id"]))
	for _, step := range []struct {
		action, suffix string
		status         int
	}{
		{"IgnorarMovimentacaoExtratoBancarioAction", "/ignorar", 1},
		{"DesfazerIgnorarMovimentacaoExtratoBancarioAction", "/desfazer-ignorar", 0},
		{"IncluirLancamentoMovimentacaoExtratoBancarioAction", "/lancamento", 2},
		{"EstornarLancamentoMovimentacaoExtratoBancarioAction", "/estornar", 0},
		{"VincularContaMovimentacaoExtratoBancarioAction", "/vinculo-conta", 3},
	} {
		response := server.mutate(path+step.suffix, contract.operations[step.action], object{"historico": "Fictional entry"})
		if response.status >= http.StatusBadRequest || movements[0]["situacao"] != step.status {
			t.Fatalf("%s did not update the movement in the statement", step.action)
		}
		if step.status == 2 && seed.Records[recordPath("/caixa", asID(field(movements[0], "lancamentoCaixa.id")))] == nil {
			t.Fatal("the reconciliation did not create a cash entry")
		}
	}
	if len(seed.Lists["/caixa"]) != 0 {
		t.Fatal("the reversal did not remove the cash entry")
	}
}

func TestPostingAndReversalChangeFinancialAndStockCollections(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{
		Access: "test-access", Refresh: "test-refresh",
		Records: map[string]object{"/produtos/8": {"id": 8}}, Lists: map[string]map[int64]object{},
	}
	server, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	order := server.create("/pedidos", object{
		"deposito": object{"id": 3}, "itens": []object{{"produto": object{"id": 8}, "quantidade": 2, "valorUnitario": 15}},
	})
	path := recordPath("/pedidos", order)
	for _, step := range []struct{ suffix, operation string }{
		{"/lancar-contas", "LancarContasPedidoAction"},
		{"/lancar-estoque", "LancarEstoquePedidoAction"},
	} {
		response := server.mutate(path+step.suffix, contract.operations[step.operation], nil)
		if response.status != http.StatusNoContent {
			t.Fatalf("%s returned %d", step.operation, response.status)
		}
	}
	accounts := sortedRows(seed.Lists["/contas-receber"], true)
	if len(accounts) != 1 || amount(accounts[0]["valor"]) != 30 {
		t.Fatal("posting did not create the receivable")
	}
	stock := seed.Records["/estoque/8"]
	deposits := objectRows(stock["depositos"])
	if amount(stock["saldo"]) != -2 || len(deposits) != 1 || amount(deposits[0]["saldo"]) != -2 {
		t.Fatal("posting did not update total and deposit stock")
	}
	server.mutate(path+"/estornar-estoque", contract.operations["EstornarEstoquePedidoAction"], nil)
	server.mutate(path+"/estornar-contas", contract.operations["EstornarContasPedidoAction"], nil)
	if len(seed.Lists["/contas-receber"]) != 0 || amount(stock["saldo"]) != 0 || amount(deposits[0]["saldo"]) != 0 {
		t.Fatal("the reversal did not undo the posting")
	}
}

func TestServiceOrderStockUsesPartsFromWrite(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{
		Access: "test-access", Refresh: "test-refresh", Lists: map[string]map[int64]object{},
		Records: map[string]object{"/produtos/7": {"id": 7}},
	}
	server, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	id := server.create("/ordem-servico", object{"assistenciaTecnica": object{"pecas": []object{{
		"produto": object{"id": 7}, "quantidade": 2, "valorUnitario": 20,
	}}}})
	path := recordPath("/ordem-servico", id)
	if _, ok := seed.Records[path]["assistenciaTecnica"]; ok {
		t.Fatal("write-only parts leaked into the service-order detail")
	}
	op := contract.operations["LancarEstoqueOrdemServicoAction"]
	res := server.mutate(path+"/lancar-estoque", op, object{"deposito": object{"id": 1}})
	if res.status != http.StatusNoContent || amount(seed.Records["/estoque/7"]["saldo"]) != -2 {
		t.Fatalf("stock posting returned HTTP %d or failed to debit the part", res.status)
	}
}
