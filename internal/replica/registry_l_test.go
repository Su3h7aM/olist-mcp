package replica

import (
	"bytes"
	"testing"
)

func TestDecodeServiceOrderPage(t *testing.T) {
	pageBody := []byte(`{"itens":[{"id":42,"situacao":6,"data":"2026-11-29","dataPrevista":"2026-12-01 09:30:00","valor":123.45,"numeroOrdemServico":"OS-42","cliente":{"id":7,"nome":"Customer"},"marcadores":[{"descricao":"Review"}]}],"paginacao":{"limit":100,"offset":0,"total":1}}`)
	page, err := DecodeServiceOrderPage(pageBody, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Page.Limit != 100 || page.Page.Offset != 0 || page.Page.Total != 1 || !bytes.Equal(page.Items[0], []byte(`{"id":42,"situacao":6,"data":"2026-11-29","dataPrevista":"2026-12-01 09:30:00","valor":123.45,"numeroOrdemServico":"OS-42","cliente":{"id":7,"nome":"Customer"},"marcadores":[{"descricao":"Review"}]}`)) {
		t.Fatalf("unexpected page: %+v", page)
	}

	record := []byte(`{"id":42,"situacao":6,"data":"2026-11-29","dataPrevista":"2026-12-01 09:30:00","valor":123.45,"numeroOrdemServico":"OS-42","cliente":{"id":7,"nome":"Customer"},"marcadores":[{"descricao":"Review"}]}`)
	page, err = DecodeServiceOrderPage(record, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Page.Total != 1 || !bytes.Equal(page.Items[0], record) {
		t.Fatalf("single record changed: %+v", page)
	}
}

func TestDecodeServiceOrderPageRejectsInvalidShapes(t *testing.T) {
	for _, body := range []string{
		`null`,
		`{}`,
		`[]`,
		`{"id":0}`,
		`{"itens":[{"id":42},{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"id":42}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		// paginacao marks a page: a body with one and without itens is not a record.
		`{"id":42,"paginacao":{"limit":100,"offset":0,"total":1}}`,
	} {
		if _, err := DecodeServiceOrderPage([]byte(body), 100, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	if _, err := DecodeServiceOrderPage([]byte(`{"id":42}`), 100, 1); err == nil {
		t.Error("accepted a single record at a nonzero offset")
	}
}

func TestParityGroupLRegistry(t *testing.T) {
	spec, ok := ResourceByName(ServiceOrders.Name)
	if !ok {
		t.Fatal("service orders are not registered")
	}
	if spec.Resource != ServiceOrders || spec.ListOperation != ListServiceOrders || spec.Detail.Operation != GetServiceOrder || spec.MarkerOperation != GetServiceOrderMarkers {
		t.Fatalf("unexpected service order spec: %+v", spec)
	}
	if spec.Reference || spec.Unpaginated || spec.UpdateFilter != "" || spec.PartitionFilter != "situacao" {
		t.Fatalf("unexpected service order flags: %+v", spec)
	}
	wantRelations := []ResourceRelation{
		{"contact_id", Contacts}, {"seller_contact_id", Contacts},
		{"revenue_expense_category_id", revenueExpenseCategories}, {"payment_form_id", PaymentForms},
		{"price_list_id", priceLists}, {"deposit_id", deposits},
	}
	if len(spec.Relations) != len(wantRelations) {
		t.Fatalf("relations = %+v, want %+v", spec.Relations, wantRelations)
	}
	for i, want := range wantRelations {
		if spec.Relations[i] != want {
			t.Fatalf("relation %d = %+v, want %+v", i, spec.Relations[i], want)
		}
	}
	wantFields := []string{
		"status", "date", "expected_date", "amount", "service_order_number", "service_total", "service_order_total",
		"parts_total", "equipment", "equipment_serial_number", "problem_description", "notes", "quote", "quoted",
		"service_notes", "internal_notes", "commission_rate", "commission_amount", "accounting_account_id",
		"discount", "service_location_id", "completed_at", "technician",
	}
	if len(spec.typedFields) != len(wantFields) {
		t.Fatalf("typed fields = %+v", spec.typedFields)
	}
	for i, want := range wantFields {
		if spec.typedFields[i].column != want {
			t.Fatalf("typed field %d = %q, want %q", i, spec.typedFields[i].column, want)
		}
	}
}

func TestServiceOrderDependencies(t *testing.T) {
	body := []byte(`{"id":42,"contato":{"id":7},"vendedor":{"id":8},"categoria":{"id":5},"formaRecebimento":{"id":6},"idListaPreco":9,"idDeposito":10}`)
	deps, err := serviceOrderDependencies(body)
	if err != nil {
		t.Fatal(err)
	}
	want := []Dependency{
		{Resource: Contacts.Name, ID: 7}, {Resource: Contacts.Name, ID: 8},
		{Resource: revenueExpenseCategories.Name, ID: 5}, {Resource: PaymentForms.Name, ID: 6},
		{Resource: priceLists.Name, ID: 9}, {Resource: deposits.Name, ID: 10},
	}
	if len(deps) != len(want) {
		t.Fatalf("dependencies = %+v, want %+v", deps, want)
	}
	for i := range want {
		if deps[i] != want[i] {
			t.Fatalf("dependency %d = %+v, want %+v", i, deps[i], want[i])
		}
	}
}

// Olist sends fields that the contract does not document; the decoder keeps
// them in raw and must not refuse the record.
func TestServiceOrderAcceptsUndocumentedFields(t *testing.T) {
	body := []byte(`{"id":42,"situacao":"3","formaPagamento":null,"unlisted":{"a":1}}`)
	if _, id, err := serviceOrderFields(body); err != nil || id != 42 {
		t.Fatalf("detail with undocumented fields: id %d, err %v", id, err)
	}
	if page, err := DecodeServiceOrderPage([]byte(`{"itens":[{"id":42,"formaPagamento":null}],"paginacao":{"limit":100,"offset":0,"total":1}}`), 100, 0); err != nil || len(page.Items) != 1 {
		t.Fatalf("list with undocumented fields: %+v, %v", page, err)
	}
}

// Olist writes 0 for an unset price list or deposit; that is no reference.
func TestServiceOrderZeroReferenceIsUnset(t *testing.T) {
	item, _, err := serviceOrderFields([]byte(`{"id":42,"idListaPreco":0,"idDeposito":0,"contato":{"id":7}}`))
	if err != nil {
		t.Fatal(err)
	}
	refs, err := serviceOrderReferences(item, true)
	if err != nil {
		t.Fatalf("zero reference refused: %v", err)
	}
	for _, ref := range refs {
		if (ref.column == "price_list_id" || ref.column == "deposit_id") && ReferenceID(ref.value.Body()) != 0 {
			t.Fatalf("%s kept a reference for 0", ref.column)
		}
	}
	if _, err := olistReference([]byte(`-1`)); err == nil {
		t.Fatal("accepted a negative reference")
	}
}

func TestServiceOrderPaymentForm(t *testing.T) {
	for _, test := range []struct {
		body    string
		id      int64
		present bool
	}{
		{`{"id":1,"formaRecebimento":{"id":5},"formaPagamento":{"id":6},"idForma":7}`, 5, true},
		{`{"id":1,"formaPagamento":{"id":6},"idForma":7}`, 6, true},
		{`{"id":1,"idForma":7}`, 7, true},
		{`{"id":1,"formaRecebimento":null,"idForma":7}`, 0, true},
		{`{"id":1}`, 0, false},
	} {
		item, _, err := serviceOrderFields([]byte(test.body))
		if err != nil {
			t.Fatal(err)
		}
		refs, err := serviceOrderReferences(item, true)
		if err != nil {
			t.Fatal(err)
		}
		var forms []reference
		for _, ref := range refs {
			if ref.resource == PaymentForms.Name {
				forms = append(forms, ref)
			}
		}
		if len(forms) != 1 || forms[0].column != "payment_form_id" || forms[0].value.ID() != test.id || forms[0].value.Present() != test.present {
			t.Errorf("%s: payment form = %+v, want %d and present %t", test.body, forms, test.id, test.present)
		}
	}
}
