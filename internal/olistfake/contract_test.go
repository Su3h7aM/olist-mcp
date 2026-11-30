package olistfake

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func TestPinnedContract(t *testing.T) {
	path := os.Getenv("OLIST_SPEC")
	if path == "" {
		path = "../../.refs/olist-api-v3/swagger.json"
		if _, err := os.Stat(path); os.IsNotExist(err) {
			t.Skip("set OLIST_SPEC to the pinned sandbox contract")
		}
	}
	contract, err := LoadContract(path)
	if err != nil {
		t.Fatal(err)
	}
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
