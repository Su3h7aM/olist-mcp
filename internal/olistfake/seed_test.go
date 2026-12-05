package olistfake

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestStockSeedServesListAndDetail(t *testing.T) {
	contract := fixtureContract(t)
	spec, _ := replica.ResourceByName(replica.StockItems.Name)
	for _, test := range []struct {
		name, list, detail string
	}{
		{"list only", `{"idProduto":7,"sku":"Fictional","saldo":4}`, ""},
		{"detail only", "", `{"id":7,"codigo":"Fictional","saldo":4}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			seed := Seed{Access: "test-access", Refresh: "test-refresh", Records: map[string]object{}, Lists: map[string]map[int64]object{}}
			s, err := NewServer(contract, seed)
			if err != nil {
				t.Fatal(err)
			}
			row := seedRow{ids: []int64{7}, listed: []byte(test.list), detail: []byte(test.detail), record: []byte(test.list + test.detail)}
			for _, id := range []string{spec.ListOperation, spec.Detail.Operation} {
				s.seedRoute(spec, row, contract.operations[id])
			}
			get := func(path string) *httptest.ResponseRecorder {
				t.Helper()
				req := httptest.NewRequest(http.MethodGet, APIPath+path, nil)
				req.Header.Set("Authorization", "Bearer "+seed.Access)
				res := httptest.NewRecorder()
				s.ServeHTTP(res, req)
				if res.Code != http.StatusOK {
					t.Fatalf("%s: status %d", path, res.Code)
				}
				return res
			}
			page, err := replica.DecodeStockItemPage(get("/estoque").Body.Bytes(), 100, 0)
			if err != nil || len(page.Items) != 1 {
				t.Fatalf("invalid stock page: %v", err)
			}
			item := decodeObject(page.Items[0])
			if asID(item["idProduto"]) != 7 || item["sku"] != "Fictional" || item["saldo"] != 4.0 || item["id"] != nil {
				t.Fatalf("incorrect stock list row: %v", item)
			}
			detail := decodeObject(get("/estoque/7").Body.Bytes())
			if asID(detail["id"]) != 7 || detail["codigo"] != "Fictional" || detail["saldo"] != 4.0 || detail["idProduto"] != nil {
				t.Fatalf("incorrect stock detail: %v", detail)
			}
		})
	}
}
