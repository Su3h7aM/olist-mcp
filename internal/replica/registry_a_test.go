package replica

import (
	"testing"
)

func TestDecodeReferenceItems(t *testing.T) {
	for _, body := range []string{`null`, `{}`, `[]`, `{"itens":null}`, `{"itens":[{}]}`, `{"itens":[{"id":1},{"id":1}]}`} {
		if _, err := decodeReferenceItems([]byte(body), 0, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	page, err := decodeReferenceItems([]byte(`{"itens":[{"id":3},{"id":4}]}`), 0, 0)
	if err != nil || len(page.Items) != 2 || page.Page.Total != 2 || page.Page.Offset != 0 {
		t.Fatalf("items page gave %d items, total %d: %v", len(page.Items), page.Page.Total, err)
	}
	// A live response that also carries pagination keeps the same decoder.
	if _, err := decodeReferenceItems([]byte(`{"itens":[{"id":3}],"paginacao":{"limit":100,"offset":0,"total":1}}`), 0, 0); err != nil {
		t.Fatalf("items page with pagination: %v", err)
	}
	if _, err := decodeReferenceItems([]byte(`{"itens":[{"id":3}]}`), 0, 100); err == nil {
		t.Error("accepted a non-zero offset for an unpaginated response")
	}
}

// TestCatalogueLookupsAreRegistered keeps the group's list and detail
// operations bound to their tables, so a later edit cannot drop one silently.
func TestCatalogueLookupsAreRegistered(t *testing.T) {
	for _, test := range []struct{ table, list, detail string }{
		{"contact_types", ListContactTypes, ""},
		{"payment_types", ListPaymentTypes, GetPaymentType},
		{"receiving_methods", ListReceivingMethods, GetReceivingMethod},
		{"payment_methods", ListPaymentMethods, ""},
		{"shipping_methods", ListShippingMethods, GetShippingMethod},
		{"freight_methods", "", ""},
		{"carriers", "", ""},
		{"transaction_types", "", ""},
		{"ecommerce_channels", "", ""},
	} {
		spec, ok := ResourceByName(specName(t, test.table))
		if !ok || spec.TableName() != test.table || spec.ListOperation != test.list || spec.Detail.Operation != test.detail {
			t.Errorf("%s: %+v", test.table, spec)
		}
	}
}

// specName returns the coverage name of the table's resource.
func specName(t *testing.T, table string) string {
	t.Helper()
	for _, spec := range Registry() {
		if spec.TableName() == table {
			return spec.Name
		}
	}
	t.Fatalf("no resource for table %s", table)
	return ""
}
