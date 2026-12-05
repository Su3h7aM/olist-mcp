package replica

import (
	"bytes"
	"reflect"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func TestDecodePurchaseOrderPage(t *testing.T) {
	body := []byte(`{"extra":true,"itens":[{"id":42,"numero":"PO-42","situacao":0,"desconto":"1.234,56","unlisted":{"a":1}}],"paginacao":{"limit":100,"offset":0,"total":1}}`)
	page, err := DecodePurchaseOrderPage(body, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Page.Limit != 100 || page.Page.Offset != 0 || page.Page.Total != 1 || !bytes.Equal(page.Items[0], []byte(`{"id":42,"numero":"PO-42","situacao":0,"desconto":"1.234,56","unlisted":{"a":1}}`)) {
		t.Fatalf("unexpected page: %+v", page)
	}
	for _, invalid := range []string{
		`null`,
		`{}`,
		`[]`,
		`{"id":42}`,
		`{"itens":[{"id":0}],"paginacao":{"limit":100,"offset":0,"total":1}}`,
		`{"itens":[{"id":42},{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
	} {
		if _, err := DecodePurchaseOrderPage([]byte(invalid), 100, 0); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	if _, err := DecodePurchaseOrderPage([]byte(`{"itens":[{"id":42}],"paginacao":{"limit":100,"offset":1,"total":2}}`), 100, 0); err == nil {
		t.Error("accepted pagination that does not match the request")
	}
}

func TestParityGroupNRegistry(t *testing.T) {
	spec, ok := ResourceByName(PurchaseOrders.Name)
	if !ok {
		t.Fatal("purchase orders are not registered")
	}
	if spec.Resource != PurchaseOrders || spec.ListOperation != ListPurchaseOrders || spec.Detail.Operation != GetPurchaseOrder || spec.MarkerOperation != GetPurchaseOrderMarkers {
		t.Fatalf("unexpected purchase order spec: %+v", spec)
	}
	if spec.Reference || spec.Unpaginated || spec.UpdateFilter != "" || spec.PartitionFilter != "" || spec.Detail.Store == nil || spec.Detail.Dependencies == nil {
		t.Fatalf("unexpected purchase order flags or detail: %+v", spec)
	}
	wantRelations := []ResourceRelation{
		{"contact_id", Contacts}, {"revenue_expense_category_id", revenueExpenseCategories}, {"invoice_id", invoices},
	}
	if !slices.Equal(spec.Relations, wantRelations) {
		t.Fatalf("relations = %+v, want %+v", spec.Relations, wantRelations)
	}
	wantPaths := map[string]string{"contact_id": "contato", "revenue_expense_category_id": "categoria", "invoice_id": "notaFiscal"}
	if !reflect.DeepEqual(spec.listReferencePaths, wantPaths) {
		t.Fatalf("list reference paths = %+v, want %+v", spec.listReferencePaths, wantPaths)
	}
	wantCollections := []Collection{
		{Child: purchaseOrderItems, Column: "items"},
		{Child: purchaseOrderInstallments, Column: "installments", IDIsData: true},
		{Child: Resource{Name: "purchase_order_markers"}, Column: "markers"},
	}
	if !reflect.DeepEqual(spec.Collections, wantCollections) {
		t.Fatalf("collections = %+v, want %+v", spec.Collections, wantCollections)
	}
	wantFields := []string{
		"status", "number", "date", "discount_amount", "freight_amount", "product_amount", "total_amount", "expected_date",
		"freight_payer", "notes", "internal_notes", "sale_freight_amount",
	}
	if len(spec.typedFields) != len(wantFields) {
		t.Fatalf("typed fields = %+v", spec.typedFields)
	}
	for i, want := range wantFields {
		if spec.typedFields[i].column != want {
			t.Fatalf("typed field %d = %q, want %q", i, spec.typedFields[i].column, want)
		}
	}
	for _, test := range []struct {
		resource Resource
		parent   Resource
		column   string
		fields   []string
	}{
		{purchaseOrderItems, PurchaseOrders, "purchase_order_id", []string{"gtin", "quantity", "unit_price_amount", "ipi"}},
		{purchaseOrderInstallments, PurchaseOrders, "purchase_order_id", []string{"olist_id", "number", "days", "due_date", "amount", "accounting_account_id", "payment_instrument", "notes"}},
	} {
		child, ok := ResourceByName(test.resource.Name)
		if !ok || child.Parent != test.parent || child.ListOperation != "" || child.Detail.Operation != "" {
			t.Fatalf("unexpected child spec: %+v", child)
		}
		if column, ok := child.ParentColumn(); !ok || column != test.column {
			t.Fatalf("%s parent column = %q, %t", test.resource.Name, column, ok)
		}
		if len(child.typedFields) != len(test.fields) {
			t.Fatalf("%s fields = %+v", test.resource.Name, child.typedFields)
		}
		for i, want := range test.fields {
			if child.typedFields[i].column != want {
				t.Fatalf("%s field %d = %q, want %q", test.resource.Name, i, child.typedFields[i].column, want)
			}
		}
	}
}

func TestParityGroupNTableNames(t *testing.T) {
	for _, test := range []struct {
		scope, field, table string
	}{
		{"ordem-compra", "itens", "purchase_order_items"},
		{"ordem-compra", "parcelas", "purchase_order_installments"},
	} {
		got, ok := vocabulary.English(vocabulary.Table, test.scope, test.field)
		if !ok || got != test.table {
			t.Fatalf("table %s/%s = %q, %t, want %q", test.scope, test.field, got, ok, test.table)
		}
	}
}

func TestPurchaseOrderReferenceBody(t *testing.T) {
	// The shared reference decoder owns the shapes: an absent key is no
	// observation, null and 0 clear the stored key, and an invalid value fails
	// the observation.
	for _, raw := range []string{`null`, `0`, `"0"`, `{"id":0}`} {
		refs, err := purchaseOrderReferences(fields{"contato": []byte(raw)})
		if err != nil || len(refs) != 3 || !refs[0].value.Present() || refs[0].value.ID() != 0 || refs[0].value.Body() != nil {
			t.Errorf("%s: refs %+v, error %v", raw, refs, err)
		}
	}
	for _, test := range []struct{ raw, want string }{
		{`7`, `{"id":7}`},
		{`"7"`, `{"id":7}`},
		{`{"id":7,"nome":"Supplier"}`, `{"id":7,"nome":"Supplier"}`},
		{`{"id":"7","nome":"Supplier"}`, `{"id":7,"nome":"Supplier"}`},
	} {
		refs, err := purchaseOrderReferences(fields{"contato": []byte(test.raw)})
		if err != nil || len(refs) != 3 || refs[0].value.ID() != 7 || string(refs[0].value.Body()) != test.want {
			t.Errorf("%s: refs %+v, error %v, want %s", test.raw, refs, err, test.want)
		}
	}
	refs, err := purchaseOrderReferences(fields{})
	if err != nil || len(refs) != 3 || refs[0].value.Present() {
		t.Errorf("absent: refs %+v, error %v", refs, err)
	}
	for _, raw := range []string{`-1`, `{"id":-1}`, `{"id":"-1"}`, `{"id":"bad"}`, `{}`, `"bad"`, `[]`, `true`} {
		if _, err := purchaseOrderReferences(fields{"contato": []byte(raw)}); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestPurchaseOrderReferencesRejectInvalidIDs(t *testing.T) {
	for _, raw := range []string{`{"id":"-1"}`, `{"id":"bad"}`, `{}`} {
		if _, err := purchaseOrderReferences(fields{"contato": []byte(raw)}); err == nil {
			t.Errorf("accepted supplier reference %s", raw)
		}
	}
}

func TestPurchaseOrderDependencies(t *testing.T) {
	body := []byte(`{"id":42,"contato":{"id":7},"categoria":{"id":5},"notaFiscal":{"id":9},"itens":[{"produto":{"id":11}},{"produto":12},{"produto":{"id":0}}]}`)
	deps, err := purchaseOrderDependencies(body)
	if err != nil {
		t.Fatal(err)
	}
	want := []Dependency{
		{Resource: Contacts.Name, ID: 7}, {Resource: revenueExpenseCategories.Name, ID: 5},
		{Resource: invoices.Name, ID: 9}, {Resource: Products.Name, ID: 11}, {Resource: Products.Name, ID: 12},
	}
	if !reflect.DeepEqual(deps, want) {
		t.Fatalf("dependencies = %+v, want %+v", deps, want)
	}
}
