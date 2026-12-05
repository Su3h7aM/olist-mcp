package replica

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestDecodePriceListPage(t *testing.T) {
	pageBody := []byte(`{"itens":[{"id":9,"descricao":"Standard","acrescimoDesconto":10.5}],"paginacao":{"limit":100,"offset":0,"total":1}}`)
	page, err := DecodePriceListPage(pageBody, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Page.Limit != 100 || page.Page.Offset != 0 || page.Page.Total != 1 || !bytes.Equal(page.Items[0], []byte(`{"id":9,"descricao":"Standard","acrescimoDesconto":10.5}`)) {
		t.Fatalf("unexpected page: %+v", page)
	}
}

// A key that the contract does not list is not a reason to refuse a page
// (0109 rule 1).
func TestDecodePriceListPageAcceptsUndocumentedKeys(t *testing.T) {
	body := `{"itens":[{"id":9,"extra":true}],"paginacao":{"limit":100,"offset":0,"total":1},"extra":true}`
	page, err := DecodePriceListPage([]byte(body), 100, 0)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("page with an undocumented key: %+v, %v", page, err)
	}
}

func TestDecodePriceListPageRejectsInvalidShapes(t *testing.T) {
	for _, body := range []string{
		`null`,
		`{}`,
		`[]`,
		`{"id":0}`,
		`{"itens":[{"id":9},{"id":9}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"id":9}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
	} {
		if _, err := DecodePriceListPage([]byte(body), 100, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestParityGroupJRegistry(t *testing.T) {
	spec, ok := ResourceByName(priceLists.Name)
	if !ok {
		t.Fatal("price lists are not registered")
	}
	if spec.Resource != priceLists || spec.ListOperation != ListPriceLists || spec.Detail.Operation != GetPriceList {
		t.Fatalf("unexpected price list spec: %+v", spec)
	}
	if !spec.Reference || spec.Unpaginated || spec.UpdateFilter != "" {
		t.Fatalf("unexpected price list flags: %+v", spec)
	}
	if len(spec.Relations) != 0 {
		t.Fatalf("price list relations = %+v, want none", spec.Relations)
	}
	wantFields := []string{"description", "markup_discount_percentage"}
	if len(spec.typedFields) != len(wantFields) {
		t.Fatalf("price list typed fields = %+v", spec.typedFields)
	}
	for i, want := range wantFields {
		if spec.typedFields[i].column != want {
			t.Fatalf("price list typed field %d = %q, want %q", i, spec.typedFields[i].column, want)
		}
	}
	// An embedded price list (order detail, ListaPrecoResponseModel) carries
	// nome; the list and the detail carry descricao.
	if spec.typedFields[0].detailPath != "descricao" || spec.typedFields[0].fallbackPath != "nome" {
		t.Fatalf("price list name paths = %+v", spec.typedFields[0])
	}
	if spec.onReferenceDetail == nil {
		t.Fatal("price lists store no exceptions on a reference detail")
	}

	exceptions, ok := ResourceByName(priceListExceptions.Name)
	if !ok {
		t.Fatal("price list exceptions are not registered")
	}
	if exceptions.Parent != priceLists {
		t.Fatalf("exceptions parent = %+v, want price lists", exceptions.Parent)
	}
	wantExceptionRelations := []ResourceRelation{{"price_list_id", priceLists}, {"product_id", Products}, {"service_id", Services}}
	if len(exceptions.Relations) != len(wantExceptionRelations) {
		t.Fatalf("exception relations = %+v", exceptions.Relations)
	}
	for i, want := range wantExceptionRelations {
		if exceptions.Relations[i] != want {
			t.Fatalf("exception relation %d = %+v, want %+v", i, exceptions.Relations[i], want)
		}
	}
	if column, ok := exceptions.ParentColumn(); !ok || column != "price_list_id" {
		t.Fatalf("exception parent column = %q, %t", column, ok)
	}

	installments, ok := ResourceByName(orderInstallments.Name)
	if !ok {
		t.Fatal("order installments are not registered")
	}
	if installments.Parent != Orders {
		t.Fatalf("installment parent = %+v, want orders", installments.Parent)
	}
	wantInstallmentRelations := []ResourceRelation{{"order_id", Orders}, {"payment_form_id", PaymentForms}, {"payment_channel_id", paymentChannels}}
	if len(installments.Relations) != len(wantInstallmentRelations) {
		t.Fatalf("installment relations = %+v", installments.Relations)
	}
	for i, want := range wantInstallmentRelations {
		if installments.Relations[i] != want {
			t.Fatalf("installment relation %d = %+v, want %+v", i, installments.Relations[i], want)
		}
	}
	if column, ok := installments.ParentColumn(); !ok || column != "order_id" {
		t.Fatalf("installment parent column = %q, %t", column, ok)
	}
	wantInstallmentFields := []string{"days", "date", "amount", "notes", "external_id", "external_payment_id"}
	if len(installments.typedFields) != len(wantInstallmentFields) {
		t.Fatalf("installment typed fields = %+v", installments.typedFields)
	}
	for i, want := range wantInstallmentFields {
		if installments.typedFields[i].column != want {
			t.Fatalf("installment typed field %d = %q, want %q", i, installments.typedFields[i].column, want)
		}
	}
}

// The contract pins excecoes as a single object, but the live detail returns an
// array of them; the store accepts both shapes (coordinator decision 0104).
func TestPriceListExceptionShapes(t *testing.T) {
	array, err := priceListExceptionRows(fields{"excecoes": []byte(`[{"idProduto":22,"codigo":"C-1","preco":10.5}]`)})
	if err != nil || len(array) != 1 {
		t.Fatalf("array shape: %v, %v", array, err)
	}
	single, err := priceListExceptionRows(fields{"excecoes": []byte(`{"idProduto":22,"codigo":"C-1","preco":10.5}`)})
	if err != nil || len(single) != 1 {
		t.Fatalf("single shape: %v, %v", single, err)
	}
	if empty, err := priceListExceptionRows(fields{}); err != nil || empty != nil {
		t.Fatalf("missing shape: %v, %v", empty, err)
	}
}

// Olist writes 0 for an unset product reference; that is no reference.
func TestPriceListDependenciesSkipZeroProduct(t *testing.T) {
	deps, err := priceListDependencies([]byte(`{"id":9,"excecoes":[{"idProduto":0},{"idProduto":22}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(deps) != 1 || deps[0] != (Dependency{Resource: Products.Name, ID: 22}) {
		t.Fatalf("dependencies = %+v", deps)
	}
}

func TestOrderInstallmentRows(t *testing.T) {
	var f fields
	if err := json.Unmarshal([]byte(`{"pagamento":{"parcelas":[{"dias":7,"data":"2026-12-05","valor":12.375,"observacoes":"Note"}]}}`), &f); err != nil {
		t.Fatal(err)
	}
	rows, err := orderInstallmentRows(f)
	if err != nil || len(rows) != 1 {
		t.Fatalf("installment rows: %v, %v", rows, err)
	}
	if empty, err := orderInstallmentRows(fields{}); err != nil || empty != nil {
		t.Fatalf("missing installments: %v, %v", empty, err)
	}
}

// An absent reference keeps the stored key (the SQL writes excluded only when
// the payload carries the key), an explicit null or 0 clears it, and a
// negative ID is rejected.
// The child links of a price list and an order installment read through the
// shared reference decoder (0109): a bare ID, numeric text and a record with a
// numeric or text id give the identity, 0 and null clear, and a negative or
// unparseable value is an error.
func TestChildLinkReferences(t *testing.T) {
	for _, test := range []struct {
		name, body string
		present    bool
		id         int64
	}{
		{name: "absent", body: ""},
		{name: "null", body: "null", present: true},
		{name: "zero", body: "0", present: true},
		{name: "zero text", body: `"0"`, present: true},
		{name: "zero padded", body: " 0 ", present: true},
		{name: "zero record", body: `{"id":0}`, present: true},
		{name: "zero text record", body: `{"id":"0"}`, present: true},
		{name: "null record", body: `{"id":null}`, present: true},
		{name: "id", body: "22", present: true, id: 22},
		{name: "id text", body: `"22"`, present: true, id: 22},
		{name: "id padded", body: `" 74 "`, present: true, id: 74},
		{name: "record", body: `{"id":22,"nome":"Receiving"}`, present: true, id: 22},
		{name: "record text id", body: `{"id":"74"}`, present: true, id: 74},
	} {
		t.Run(test.name, func(t *testing.T) {
			value, err := olistReference(json.RawMessage(test.body))
			if err != nil || value.Present() != test.present || value.ID() != test.id {
				t.Fatalf("olistReference(%q) = %+v, %v; want present %t id %d", test.body, value, err, test.present, test.id)
			}
		})
	}
	// A record must name its identity (0104): an object without an id is no link.
	for _, body := range []string{"-5", `"-5"`, `{"id":-5}`, `{"id":"-1"}`, `"nope"`, "[1]", "2.5", `{"id":1.5}`, `{"id":"1.5"}`, `{"id":{"id":5}}`, "true", `{"noid":1}`, `{"nome":"Product"}`} {
		if value, err := olistReference(json.RawMessage(body)); err == nil {
			t.Errorf("olistReference(%q) = %+v, want a rejection", body, value)
		}
	}
}

// The link keys name no column or target of their own: the parent column
// comes from ParentColumn and each target from the registry Relations.
func TestOrdinalLinkKeysResolve(t *testing.T) {
	links := map[string][]linkKey{
		priceListExceptions.Name: priceListExceptionKeys,
		orderInstallments.Name:   orderInstallmentKeys,
	}
	for name, keys := range links {
		spec, ok := ResourceByName(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if _, ok := spec.ParentColumn(); !ok {
			t.Fatalf("%s has no registered parent relation", name)
		}
		// The service link shares the payload key of the product link.
		relations := len(spec.Relations) - 1
		if _, ok := relationTarget(spec, "service_id"); ok {
			relations--
		}
		if len(keys) != relations {
			t.Fatalf("%s has %d keys for %d non-parent relations", name, len(keys), relations)
		}
		for _, key := range keys {
			if _, ok := relationTarget(spec, key.column); !ok {
				t.Errorf("%s key %q is not a registered relation", name, key.column)
			}
		}
	}
}
