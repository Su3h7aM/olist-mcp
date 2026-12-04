package olistfake

import (
	"bytes"
	"net/http/httptest"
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

// A sample body that the fake refuses would hide a broken sandbox write.
func TestEncodedSamplesDecodeInTheFake(t *testing.T) {
	c := fixtureContract(t)
	forms := 0
	for _, entry := range catalog.Operations() {
		if !entry.MirrorWrite() {
			continue
		}
		op := c.operations[entry.ID]
		sample, valid := c.SampleBody(entry.ID, 1, nil)
		if !valid {
			t.Fatalf("%s has no valid example", entry.ID)
		}
		data, media, err := c.EncodeBody(entry.ID, sample)
		if err != nil {
			t.Fatalf("%s: %v", entry.ID, err)
		}
		if op.request == nil {
			if data != nil {
				t.Errorf("%s encoded a body without a schema", entry.ID)
			}
			continue
		}
		if op.mediaType == "multipart/form-data" {
			forms++
		}
		request := httptest.NewRequest(entry.Method, "/", bytes.NewReader(data))
		request.Header.Set("Content-Type", media)
		if _, err := c.readBody(request, op); err != nil {
			t.Errorf("%s: %v", entry.ID, err)
		}
	}
	if forms == 0 {
		t.Fatal("no multipart operation was checked")
	}
}
