package olistfake

import (
	"net/http"
	"testing"
)

func TestDeletePriceException(t *testing.T) {
	contract := fixtureContract(t)
	seed := Seed{Access: "test-access", Refresh: "test-refresh", Records: map[string]object{}, Lists: map[string]map[int64]object{}}
	server, err := NewServer(contract, seed)
	if err != nil {
		t.Fatal(err)
	}
	id := server.create("/listas-precos", object{"descricao": "Fictional price list", "itens": []object{{"idProduto": 7, "preco": 42.0}, {"idProduto": 9, "preco": 43.0}}})
	path := recordPath("/listas-precos", id)
	op := contract.operations["ExcluirProdutoListaDePrecosAction"]
	if got := server.mutate(path+"/produtos/7", op, nil); got.status != http.StatusNoContent {
		t.Fatalf("delete returned %d", got.status)
	}
	if id := asID(field(seed.Records[path], "excecoes.idProduto")); id != 9 {
		t.Fatalf("remaining exception product ID = %d, want 9", id)
	}
	if got := server.mutate(path+"/produtos/7", op, nil); got.status != http.StatusNotFound {
		t.Fatalf("delete of missing exception returned %d", got.status)
	}
}
