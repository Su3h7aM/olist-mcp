package writes

import (
	"slices"
	"testing"
)

func TestPostedStockProducts(t *testing.T) {
	body := []byte(`{"itens":[{"produto":{"id":7}},{"idProduto":8},{"idProduto":7},{"produto":{"id":0}}]}`)
	if ids := postedStockProducts(body); !slices.Equal(ids, []int64{7, 8}) {
		t.Fatalf("product IDs = %v, want [7 8]", ids)
	}
}
