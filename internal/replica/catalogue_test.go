package replica

import (
	"encoding/json"
	"slices"
	"testing"
)

// The type S of an item names a service. A product type S means Simples, so
// only an item object is read for the rule.
func TestItemType(t *testing.T) {
	for body, want := range map[string]string{
		`{"id":1,"tipo":"S"}`: itemServiceType,
		`{"id":1,"tipo":"P"}`: "P",
		`{"id":1,"tipo":""}`:  "",
		`{"id":1}`:            "",
		`{"id":1,"tipo":3}`:   "",
		``:                    "",
	} {
		if got := itemType([]byte(body)); got != want {
			t.Errorf("itemType(%q) = %q, want %q", body, got, want)
		}
	}
}

func TestCatalogueDependencySkipsServices(t *testing.T) {
	var added []string
	for _, body := range []string{`{"id":1,"tipo":"S"}`, `{"id":2,"tipo":"P"}`, `{"id":3}`} {
		catalogueDependency(func(_ string, raw json.RawMessage) { added = append(added, string(raw)) }, json.RawMessage(body))
	}
	if !slices.Equal(added, []string{`{"id":2,"tipo":"P"}`, `{"id":3}`}) {
		t.Fatalf("product dependencies = %v", added)
	}
}

// Every resource that links to a product also links to a service, except the
// collections that belong to a product record.
func TestCatalogueRelationsPairProductsAndServices(t *testing.T) {
	for _, spec := range Registry() {
		_, product := relationTarget(spec, "product_id")
		_, service := relationTarget(spec, "service_id")
		owned := spec.Parent == Products && spec.Resource != productKitItems && spec.Resource != productManufacturing
		if service != (product && !owned || spec.Resource == StockMovementLogs) {
			t.Errorf("%s: product link %t, service link %t", spec.Name, product, service)
		}
	}
}
