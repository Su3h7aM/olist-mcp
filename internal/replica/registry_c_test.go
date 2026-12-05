package replica

import (
	"encoding/json"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func TestGroupCTableNames(t *testing.T) {
	for _, spec := range groupCResources() {
		op, ok := catalog.ByID(spec.ListOperation)
		if !ok {
			t.Fatalf("missing catalog operation %s", spec.ListOperation)
		}
		if table, ok := vocabulary.TableOf(op.Path[1:]); !ok || table != spec.TableName() {
			t.Errorf("%s: expected vocabulary table %q, got %q", op.Path, table, spec.TableName())
		}
	}
}

func TestDecodeCRMStageArray(t *testing.T) {
	var cases = []struct {
		body          string
		offset, total int64
		unknown       bool
	}{
		{`[{"id":1},{"id":2}]`, 0, 2, true},
		{`[{"id":3}]`, 2, 3, false},
		{`[]`, 2, 2, false},
		{`{"itens":[{"id":1},{"id":2}],"paginacao":{"limit":2,"offset":0,"total":3}}`, 0, 3, false},
	}
	for _, want := range cases {
		page, err := decodeCRMStagePage([]byte(want.body), 2, want.offset)
		if err != nil || page.Page.Total != want.total || page.Page.Offset != want.offset || page.TotalUnknown != want.unknown {
			t.Errorf("%s: got %+v, %v", want.body, page, err)
		}
	}
	for _, invalid := range []string{`null`, `[{"id":1},{"id":1}]`, `[{"id":1},{"id":2},{"id":3}]`, `[{"id":null}]`} {
		if _, err := decodeCRMStagePage([]byte(invalid), 2, 0); err == nil {
			t.Errorf("accepted invalid page %s", invalid)
		}
	}
}

func TestNormalizeEnumUsesReviewedCode(t *testing.T) {
	const userType = schemaProperties + "UsuarioModelResponse/properties/tipo"
	if got, err := normalizeEnum(json.RawMessage(`""`), userType, nil); err != nil || got == nil || *got != "standard_user" {
		t.Fatalf("empty upstream user type: %v, %v", got, err)
	}
	if _, err := normalizeEnum(json.RawMessage(`"unknown"`), userType, nil); err == nil {
		t.Fatal("accepted unknown upstream user type")
	}
}
