package replica

import (
	"slices"
	"strings"
	"testing"
)

func TestMarkerAndPaymentRegistry(t *testing.T) {
	for _, test := range []struct {
		parent, child Resource
		parentKey     string
		columns       []string
	}{
		{Orders, orderMarkers, "order_id", []string{"description"}},
		{invoices, invoiceMarkers, "invoice_id", []string{"description", "color"}},
		{quotes, Resource{Name: "quote_markers"}, "quote_id", []string{"description", "color"}},
		{PurchaseOrders, Resource{Name: "purchase_order_markers"}, "purchase_order_id", []string{"description"}},
		{ServiceOrders, Resource{Name: "service_order_markers"}, "service_order_id", []string{"description"}},
		{Receivables, Resource{Name: "receivable_markers"}, "receivable_id", []string{"description"}},
		{Payables, Resource{Name: "payable_markers"}, "payable_id", []string{"description"}},
		{crmSubjects, Resource{Name: "crm_subject_markers"}, "crm_subject_id", []string{"description", "color"}},
		{cashEntries, Resource{Name: "cash_entry_markers"}, "cash_entry_id", []string{"description"}},
		{Orders, orderIntegratedPayments, "order_id", []string{"amount", "payment_instrument_code", "intermediary_tax_id", "authorization_code", "card_brand_code"}},
		{invoices, invoiceIntegratedPayments, "invoice_id", []string{"amount", "payment_instrument_code", "intermediary_tax_id", "authorization_code", "card_brand_code"}},
	} {
		spec, ok := ResourceByName(test.child.Name)
		if !ok || spec.Parent != test.parent || spec.ListOperation != "" {
			t.Fatalf("%s: unexpected spec %+v", test.child.Name, spec)
		}
		if !slices.Equal(spec.Relations, []ResourceRelation{{test.parentKey, test.parent}}) {
			t.Errorf("%s relations = %+v", test.child.Name, spec.Relations)
		}
		var columns []string
		for _, field := range spec.typedFields {
			columns = append(columns, field.column)
		}
		if !slices.Equal(columns, test.columns) {
			t.Errorf("%s columns = %v, want %v", test.child.Name, columns, test.columns)
		}
		parent, _ := ResourceByName(test.parent.Name)
		collection, ok := parent.Collection(test.child)
		if !ok || collection.AbsentEmpty {
			t.Errorf("%s: collection of %s = %+v, %t", test.parent.Name, test.child.Name, collection, ok)
		}
	}
}

func TestSnapshotAssignmentsReplaceEveryColumn(t *testing.T) {
	spec, _ := ResourceByName(orderIntegratedPayments.Name)
	got := snapshotAssignments(spec.typedFields, "c")
	want := ",amount=excluded.amount,payment_instrument_code=excluded.payment_instrument_code,intermediary_tax_id=excluded.intermediary_tax_id" +
		",authorization_code=excluded.authorization_code,card_brand_code=excluded.card_brand_code"
	if got != want {
		t.Fatalf("payment assignments = %s", got)
	}
	spec, _ = ResourceByName(invoiceMarkers.Name)
	got = snapshotAssignments(spec.typedFields, "c")
	if !strings.HasPrefix(got, ",description=excluded.description,color=CASE ") ||
		!strings.Contains(got, "c.deleted_at IS NULL AND c.description IS NOT DISTINCT FROM excluded.description THEN c.color END") {
		t.Fatalf("invoice marker assignments = %s", got)
	}
}

func TestObservationSourceSelectsTheDeletionRule(t *testing.T) {
	for source, want := range map[observationSource]int{authoritativeObservation: 0, listObservation: tombstoneAfterMisses} {
		if got := source.misses(); got != want {
			t.Errorf("source %d: misses %d, want %d", source, got, want)
		}
	}
	if detailSource(true) != authoritativeObservation || detailSource(false) != listObservation {
		t.Errorf("detail sources: %d, %d", detailSource(true), detailSource(false))
	}
	if (childCollection{}).source != listObservation {
		t.Error("a collection without a source must use the rule that deletes later")
	}
}

// A response that carries no collection stores nothing, so these calls never
// reach the database.
func TestMarkersAndPaymentsWithoutObservation(t *testing.T) {
	ctx := t.Context()
	for _, body := range []string{`{}`, `{"pagamentosIntegrados":null}`} {
		item, err := decodeObject([]byte(body), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := Orders.storeIntegratedPayments(ctx, nil, "account", 1, 2, item); err != nil {
			t.Errorf("payments %s: %v", body, err)
		}
	}
	item, err := decodeObject([]byte(`{"pagamentosIntegrados":"none"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := Orders.storeIntegratedPayments(ctx, nil, "account", 1, 2, item); err == nil {
		t.Error("accepted a payment field that is not a collection")
	}
	if err := Orders.storeMarkerRows(ctx, nil, "account", 1, 2, 2, []byte(`null`), authoritativeObservation); err != nil {
		t.Errorf("null markers: %v", err)
	}
}

func TestIntegratedPaymentDecode(t *testing.T) {
	// The collection reads as an array or as one object (0109 rule 4).
	for body, want := range map[string]int{
		`{"pagamentosIntegrados":[]}`:                        0,
		`{"pagamentosIntegrados":[{"valor":1},{"valor":2}]}`: 2,
		`{"pagamentosIntegrados":{"valor":1}}`:               1,
	} {
		item, err := decodeObject([]byte(body), nil)
		if err != nil {
			t.Fatal(err)
		}
		payments, err := item.collection(integratedPaymentsPath)
		if err != nil || !payments.Present() || len(payments.Rows()) != want {
			t.Errorf("%s: present %t, rows %d, err %v", body, payments.Present(), len(payments.Rows()), err)
		}
	}
}
