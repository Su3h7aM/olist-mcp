package writes

import (
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestVariantCostReadBackTargets(t *testing.T) {
	routes := replicaRefreshRoutes(replica.Registry())
	for _, test := range []struct {
		intent Intent
		result string
		paths  []string
	}{
		{Intent{OperationID: "ExcluirProdutoVariacaoCustoAction", Path: "/produtos/7/variacoes/8/custos/1"}, "",
			[]string{"/produtos/7/variacoes/8/custos/1", "/produtos/8/custos/1"}},
		{Intent{OperationID: "IncluirVariacoesCustoEmLoteAction", Path: "/produtos/7/variacoes/custos"}, `[{"idVariacao":8},{"idVariacao":9}]`,
			[]string{"/produtos/7/variacoes/custos", "/produtos/8/custos", "/produtos/9/custos"}},
	} {
		var paths []string
		for _, target := range readBackTargets(routes, test.intent, nil, []byte(test.result)) {
			paths = append(paths, target.mutationPath)
		}
		if !slices.Equal(paths, test.paths) {
			t.Errorf("%s refreshes %v, want %v", test.intent.OperationID, paths, test.paths)
		}
	}
}
