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

func TestDecodePriceListPageRejectsInvalidShapes(t *testing.T) {
	for _, body := range []string{
		`null`,
		`{}`,
		`[]`,
		`{"id":0}`,
		`{"itens":[{"id":9},{"id":9}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[{"id":9}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
		`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0},"extra":true}`,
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
	wantFields := []string{"name", "description", "markup_discount_percentage"}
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
	if spec.typedFields[0].detailPath != "descricao" || spec.typedFields[0].listPath != "nome" {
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
	wantExceptionRelations := []ResourceRelation{{"price_list_id", priceLists}, {"product_id", Products}}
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
	wantInstallmentRelations := []ResourceRelation{{"order_id", Orders}, {"receiving_method_id", receivingMethods}, {"payment_method_id", paymentMethods}}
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
func TestChildLinkBody(t *testing.T) {
	for _, body := range []string{"", "null", "0", `"0"`, " 0 "} {
		if got, err := childLinkBody(json.RawMessage(body)); err != nil || got != nil {
			t.Errorf("childLinkBody(%q) = %q, %v", body, got, err)
		}
	}
	for body, want := range map[string]string{
		"22":                           `{"id":22}`,
		`"22"`:                         `{"id":22}`,
		`" 74 "`:                       `{"id":74}`,
		`{"id":22,"nome":"Receiving"}`: `{"id":22}`,
		`{"id":"74"}`:                  `{"id":74}`,
	} {
		got, err := childLinkBody(json.RawMessage(body))
		if err != nil {
			t.Errorf("childLinkBody(%q) failed: %v", body, err)
		} else if string(got) != want {
			t.Errorf("childLinkBody(%q) = %q, want %q", body, got, want)
		}
	}
	// An ID inside an object follows the same rule as a bare ID: 0 and null
	// clear, a negative or unparseable identity is rejected.
	for _, body := range []string{"", "null", "0", `"0"`, `{"id":0}`, `{"id":"0"}`, `{"id":null}`, `{"id":0,"nome":"Receiving"}`} {
		if got, err := childLinkBody(json.RawMessage(body)); err != nil || got != nil {
			t.Errorf("childLinkBody(%q) = %q, %v, want clear", body, got, err)
		}
	}
	for _, body := range []string{"-5", `"-5"`, `{"id":-5}`, `{"id":"-1"}`, `"nope"`, "[1]", "2.5", `{"id":1.5}`, `{"id":"1.5"}`, `{"noid":1}`, `{"id":{"id":5}}`, "true"} {
		if got, err := childLinkBody(json.RawMessage(body)); err == nil {
			t.Errorf("childLinkBody(%q) = %q, want rejection", body, got)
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
		if len(keys) != len(spec.Relations)-1 {
			t.Fatalf("%s has %d keys for %d non-parent relations", name, len(keys), len(spec.Relations)-1)
		}
		for _, key := range keys {
			if _, ok := relationTarget(spec, key.column); !ok {
				t.Errorf("%s key %q is not a registered relation", name, key.column)
			}
		}
	}
}
