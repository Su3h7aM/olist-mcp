package olistfake

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func TestPinnedContract(t *testing.T) {
	contract := fixtureContract(t)
	if len(contract.operations) != len(catalog.Operations()) {
		t.Fatal("incomplete sandbox contract")
	}
	status := contract.operations["AtualizarSituacaoPedidoAction"]
	for _, body := range []object{{}, {"situacao": "3"}, {"situacao": 998.0}} {
		if status.request.Validate(body) == nil {
			t.Fatal("accepted invalid status request")
		}
	}
	if err := status.request.Validate(object{"situacao": 3.0}); err != nil {
		t.Fatal(err)
	}
}

func TestRejectUnpinnedContract(t *testing.T) {
	path := filepath.Join(t.TempDir(), "swagger.json")
	if err := os.WriteFile(path, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadContract(path); err == nil {
		t.Fatal("accepted an unpinned contract")
	}
}

func TestMutationSamplesFitPinnedContract(t *testing.T) {
	c := fixtureContract(t)
	for _, op := range catalog.Operations() {
		if _, valid := c.SampleBody(op.ID, 1, nil); !valid {
			t.Errorf("%s has no valid example", op.ID)
		}
	}
}
