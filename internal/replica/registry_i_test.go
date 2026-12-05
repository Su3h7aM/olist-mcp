package replica

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

func TestParityGroupIRegistry(t *testing.T) {
	shipment, ok := ResourceByName(shipments.Name)
	if !ok || shipment.Resource != shipments || shipment.ListOperation != ListShipments || shipment.Detail.Operation != GetShipment || shipment.Detail.Store == nil {
		t.Fatalf("unexpected shipment spec: %+v", shipment)
	}
	if shipment.Reference || shipment.Unpaginated || shipment.UpdateFilter != "" || !slices.Equal(shipment.Relations, []ResourceRelation{{"shipping_method_id", shippingMethods}}) {
		t.Fatalf("unexpected shipment flags or relations: %+v", shipment)
	}
	packages, ok := ResourceByName(shipmentPackages.Name)
	if !ok || packages.Resource != shipmentPackages || packages.Parent != shipments || packages.ListOperation != "" || packages.Detail.Operation != "" {
		t.Fatalf("unexpected package spec: %+v", packages)
	}
	wantRelations := []ResourceRelation{
		{"shipment_id", shipments}, {"order_id", Orders}, {"invoice_id", invoices},
		{"contact_id", Contacts}, {"freight_method_id", freightMethods}, {"carrier_contact_id", Contacts},
	}
	if !slices.Equal(packages.Relations, wantRelations) {
		t.Fatalf("package relations = %+v, want %+v", packages.Relations, wantRelations)
	}
	if column, ok := packages.ParentColumn(); !ok || column != "shipment_id" {
		t.Fatalf("package parent column = %q, %t", column, ok)
	}
	wantShipmentFields := []string{"identification", "date", "object_count"}
	wantPackageFields := []string{
		"date", "status", "object_type", "object_id", "issue_date", "sale_number", "sale_date", "sale_status",
		"invoice_number", "invoice_date", "invoice_status", "packaging_id", "packaging_type", "packaging_description",
		"width", "height", "length", "diameter", "gross_weight", "volume_count", "tracking_code", "tracking_url",
		"has_declared_value", "declared_value", "has_delivery_receipt",
	}
	for _, test := range []struct {
		name   string
		fields []typedField
		want   []string
	}{
		{shipments.Name, shipment.typedFields, wantShipmentFields},
		{shipmentPackages.Name, packages.typedFields, wantPackageFields},
	} {
		got := make([]string, len(test.fields))
		for i, field := range test.fields {
			got[i] = field.column
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%s fields = %v, want %v", test.name, got, test.want)
		}
	}
	if !shipment.typedFields[2].listOnly || shipment.typedFields[2].listPath != "quantidadeObjetos" {
		t.Fatalf("list-only object count = %+v", shipment.typedFields[2])
	}
}

func TestDecodeShipmentPage(t *testing.T) {
	body := []byte(`{"itens":[{"id":42,"identificacao":"GROUP-42","data":"2026-11-29","quantidadeObjetos":2,"formaEnvio":{"id":14,"nome":"Carrier service"},"undocumented":{"kept":true}}],"paginacao":{"limit":100,"offset":0,"total":1},"undocumentedEnvelope":true}`)
	page, err := decodeShipmentPage(body, 100, 0)
	if err != nil || len(page.Items) != 1 || page.Page.Total != 1 {
		t.Fatalf("page = %+v, error %v", page, err)
	}
	for _, invalid := range []string{
		// The decode checks the identity, not the reference set: a negative
		// reference fails in the shared decoder when the store reads it (0109).
		`null`, `{}`, `[]`, `{"id":0}`,
		`{"itens":[{"id":42},{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
	} {
		if _, err := decodeShipmentPage([]byte(invalid), 100, 0); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

func TestShipmentDependencies(t *testing.T) {
	body := []byte(`{"id":42,"formaEnvio":{"id":14},"expedicoes":[
		{"id":55,"venda":{"id":7},"notaFiscal":{"id":9},"destinatario":{"id":11},"logistica":{"formaFrete":{"id":15},"transportador":{"id":16}}},
		{"id":56,"venda":{"id":7},"notaFiscal":{"id":0},"destinatario":{"id":0},"logistica":{"formaFrete":{"id":0},"transportador":{"id":16}}}
	]}`)
	deps, err := shipmentDependencies(body)
	if err != nil {
		t.Fatal(err)
	}
	want := []Dependency{
		{Resource: shippingMethods.Name, ID: 14},
		{Resource: invoices.Name, ID: 9}, {Resource: Contacts.Name, ID: 11},
		// These targets have no detail operation, but the dependency list keeps
		// the documented identity and the sync ignores it.
		{Resource: freightMethods.Name, ID: 15}, {Resource: Contacts.Name, ID: 16},
	}
	if !slices.Equal(deps, want) {
		t.Fatalf("dependencies = %+v, want %+v", deps, want)
	}
	for _, dep := range deps {
		spec, ok := ResourceByName(dep.Resource)
		if !ok || !spec.Reference {
			t.Fatalf("dependency %+v has no reference resource", dep)
		}
	}
	for _, invalid := range []string{
		`null`, `{}`, `{"id":42,"expedicoes":{}}`, `{"id":42,"expedicoes":[{"id":0}]}`,
	} {
		if _, err := shipmentDependencies([]byte(invalid)); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	reads, err := shipmentRelatedReads(42, body)
	if err != nil || !reflect.DeepEqual(reads, []RelatedRead{{Resource: Orders.Name, Operation: GetOrder, PathIDs: map[string]int64{"idPedido": 7}}}) {
		t.Fatalf("related reads = %+v, error %v", reads, err)
	}
	if deps, err := shipmentDependencies([]byte(`{"id":42,"expedicoes":[]}`)); err != nil || len(deps) != 0 {
		t.Fatalf("empty package collection = %+v, error %v", deps, err)
	}
}

func TestShipmentPackageZeroReferencesAreUnset(t *testing.T) {
	for _, raw := range []string{`0`, `{"id":0}`} {
		body := fmt.Appendf(nil, `{"id":55,"venda":%s,"notaFiscal":%s,"destinatario":%s,"logistica":{"formaFrete":%s,"transportador":%s}}`, raw, raw, raw, raw, raw)
		item, id, err := shipmentPackageRecord(body)
		if err != nil || id != 55 {
			t.Fatalf("package identity for %s = %d, error %v", raw, id, err)
		}
		refs, err := shipmentPackageReferences(item)
		if err != nil {
			t.Fatalf("package references for %s: error %v", raw, err)
		}
		for _, ref := range refs {
			if ref.value.ID() != 0 {
				t.Errorf("%s kept a reference for %s", ref.column, raw)
			}
		}
	}
	if _, _, err := shipmentRecord([]byte(`{"id":42,"formaEnvio":0}`)); err != nil {
		t.Fatalf("bare zero shipping method refused: %v", err)
	}
	for _, invalid := range []string{
		`{"id":55,"venda":{"id":-1}}`,
		`{"id":55,"venda":-1}`,
		`{"id":55,"venda":"-1"}`,
		`{"id":55,"notaFiscal":{"id":-1}}`,
		`{"id":55,"destinatario":{"id":-1}}`,
		`{"id":55,"logistica":{"formaFrete":{"id":-1}}}`,
		`{"id":55,"logistica":{"transportador":{"id":-1}}}`,
	} {
		if _, _, err := shipmentPackageRecord([]byte(invalid)); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}
