package replica

import (
	"encoding/json"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func TestParityGroupKRegistry(t *testing.T) {
	spec, ok := ResourceByName(quotes.Name)
	if !ok {
		t.Fatal("quotes are not registered")
	}
	if spec.Resource != quotes || !spec.Reference || spec.ListOperation != ListQuotes || spec.Detail.Operation != GetQuote ||
		spec.MarkerOperation != ListQuoteMarkers || spec.Detail.Store == nil || spec.Detail.Related == nil ||
		spec.Detail.StoreRelated == nil || spec.Detail.RefreshClearsMarkers {
		t.Fatalf("unexpected quote spec: %+v", spec)
	}
	if spec.Unpaginated || spec.UpdateFilter != "" || spec.PartitionFilter != "" {
		t.Fatalf("unexpected quote flags: %+v", spec)
	}
	wantRelations := []ResourceRelation{
		{"contact_id", Contacts}, {"price_list_id", priceLists}, {"transaction_type_id", transactionTypes},
		{"seller_id", sellers}, {"carrier_contact_id", Contacts}, {"shipping_method_id", shippingMethods},
		{"freight_method_id", freightMethods},
	}
	if len(spec.Relations) != len(wantRelations) {
		t.Fatalf("quote relations = %+v", spec.Relations)
	}
	for i, want := range wantRelations {
		if spec.Relations[i] != want {
			t.Errorf("quote relation %d = %+v, want %+v", i, spec.Relations[i], want)
		}
	}

	items, ok := ResourceByName(quoteItems.Name)
	if !ok || items.Parent != quotes || items.ListOperation != "" || len(items.Relations) != 3 || items.Relations[2] != (ResourceRelation{"service_id", Services}) ||
		items.Relations[0] != (ResourceRelation{"quote_id", quotes}) || items.Relations[1] != (ResourceRelation{"product_id", Products}) {
		t.Fatalf("unexpected quote item spec: %+v", items)
	}
	if column, ok := items.ParentColumn(); !ok || column != "quote_id" {
		t.Fatalf("quote item parent column = %q, %t", column, ok)
	}

	templates, ok := ResourceByName(quoteTemplates.Name)
	if !ok || !templates.Reference || templates.ListOperation != ListQuoteModels || !templates.Unpaginated ||
		templates.Detail.Operation != "" || len(templates.Relations) != len(wantRelations) {
		t.Fatalf("unexpected quote template spec: %+v", templates)
	}
	for _, field := range templates.typedFields {
		if field.detailOnly || field.listOnly {
			t.Errorf("template field %q is limited to one response", field.column)
		}
	}
	if len(templates.typedFields) != len(quoteTypedFields) {
		t.Fatalf("template fields = %d, want %d", len(templates.typedFields), len(quoteTypedFields))
	}
}

func TestQuoteTemplateFieldsKeepTheQuoteTypes(t *testing.T) {
	fields := quoteTemplateFields()
	for i, field := range fields {
		if field.column != quoteTypedFields[i].column || field.cast != quoteTypedFields[i].cast ||
			field.detailPath != quoteTypedFields[i].detailPath || field.enum != quoteTypedFields[i].enum {
			t.Fatalf("field %d = %+v, want the quote field without its response limit", i, field)
		}
	}
	// The copy must not change the fields that the quote detail uses.
	if !quoteTypedFields[6].detailOnly {
		t.Fatal("clone cleared the detail flag of the source field")
	}
}

func TestQuoteReferences(t *testing.T) {
	// A present reference names a row, or names none (null or zero); an absent
	// field keeps the stored key.
	for _, test := range []struct {
		body                            string
		carrier                         int64
		shipping                        int64
		carrierPresent, shippingPresent bool
	}{
		{`{"contato":{"id":7},"vendedor":{"id":8},"transportador":{"id":4,"idFormaEnvio":3,"idFormaFrete":6}}`, 4, 3, true, true},
		{`{"contato":{"id":7}}`, 0, 0, false, false},
		{`{"transportador":null}`, 0, 0, true, true},
		{`{"transportador":{"id":4}}`, 4, 0, true, false},
		{`{"transportador":{"id":4,"idFormaEnvio":0}}`, 4, 0, true, true},
		{`{"transportador":{"id":4,"idFormaEnvio":null}}`, 4, 0, true, true},
		{`{"transportador":{"id":4,"idFormaEnvio":"3"}}`, 4, 3, true, true},
		{`{"transportador":4}`, 4, 0, true, false},
		{`{"transportador":{"id":null,"idFormaEnvio":3}}`, 0, 3, true, true},
	} {
		var quote fields
		if json.Unmarshal([]byte(test.body), &quote) != nil {
			t.Fatalf("%s: invalid fixture", test.body)
		}
		references, err := quoteReferences(quote)
		if err != nil {
			t.Fatalf("%s: %v", test.body, err)
		}
		carrier, shipping := references[4].value, references[5].value
		if carrier.ID() != test.carrier || carrier.Present() != test.carrierPresent {
			t.Errorf("%s: carrier = %+v, want id %d present %t", test.body, carrier, test.carrier, test.carrierPresent)
		}
		if shipping.ID() != test.shipping || shipping.Present() != test.shippingPresent {
			t.Errorf("%s: shipping = %+v, want id %d present %t", test.body, shipping, test.shipping, test.shippingPresent)
		}
	}
	// An object reference without an id and a negative id are contract breaks.
	for _, body := range []string{
		`{"contato":{}}`,
		`{"contato":{"id":-1}}`,
		`{"transportador":{}}`,
		`{"transportador":{"id":-2}}`,
		`{"transportador":{"id":4,"idFormaEnvio":-1}}`,
		`{"transportador":{"id":4,"idFormaFrete":"-6"}}`,
	} {
		var quote fields
		if json.Unmarshal([]byte(body), &quote) != nil {
			t.Fatalf("invalid fixture %s", body)
		}
		if _, err := quoteReferences(quote); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestQuoteStatus(t *testing.T) {
	for _, test := range []struct{ body, want string }{
		{`"Aprovado"`, "Aprovado"},
		{`"Modelo"`, "Modelo"},
		{`"Em aberto"`, "Em aberto"},
		// A word that the enum does not map stays as Olist writes it.
		{`"Aguardando retorno"`, "Aguardando retorno"},
		{`7`, "7"},
	} {
		status, err := quoteStatusField.codeValue(fields{"situacao": json.RawMessage(test.body)})
		if err != nil || status == nil || *status != test.want {
			t.Errorf("status %s = %v, %v, want %q", test.body, status, err, test.want)
		}
	}
	for _, body := range []string{`null`, `""`} {
		if status, err := quoteStatusField.codeValue(fields{"situacao": json.RawMessage(body)}); err != nil || status != nil {
			t.Errorf("status %s = %v, %v, want no status", body, status, err)
		}
	}
}

func TestDecodeQuotePage(t *testing.T) {
	const record = `{"id":42,"numeroProposta":"P-42","situacao":"Aprovado"}`
	for _, body := range []string{
		`{"itens":[` + record + `],"paginacao":{"limit":100,"offset":0,"total":1}}`,
		// Olist adds keys to the page object (0096).
		`{"itens":[` + record + `],"paginacao":{"limit":100,"offset":0,"total":1},"totalGeral":1,"filtro":{}}`,
	} {
		page, err := decodeQuotePage([]byte(body), 100, 0)
		if err != nil || len(page.Items) != 1 || page.Page.Total != 1 {
			t.Fatalf("page %s gave %d items: %v", body, len(page.Items), err)
		}
	}
	for _, body := range []string{`null`, `{}`, `[]`, `{"id":42}`, `{"itens":null,"paginacao":{"limit":100,"offset":0,"total":0}}`} {
		if _, err := decodeQuotePage([]byte(body), 100, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	// An empty page is a valid page.
	if page, err := decodeQuotePage([]byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`), 100, 0); err != nil || len(page.Items) != 0 {
		t.Fatalf("empty page: %v", err)
	}
	if _, err := decodeQuotePage([]byte(`{"itens":[`+record+`],"paginacao":{"limit":100,"offset":0,"total":1},"extra":true}`), 100, 100); err == nil {
		t.Error("accepted a page at a nonzero offset with a total that does not match")
	}
}

func TestDecodeQuoteTemplateList(t *testing.T) {
	record := `{"id":3,"nomeModelo":"Model","situacao":"Modelo","itens":[{"produto":{"id":1},"quantidade":1}]}`
	page, err := quoteTemplates.decodeReferenceArray([]byte("["+record+"]"), 0, 0)
	if err != nil || len(page.Items) != 1 || page.Page.Total != 1 {
		t.Fatalf("array list gave %d items: %v", len(page.Items), err)
	}
	// A live answer can hold the records in itens, as the deposit list does.
	page, err = quoteTemplates.decodeReferenceArray([]byte(`{"itens":[`+record+`]}`), 0, 0)
	if err != nil || len(page.Items) != 1 || page.Page.Total != 1 {
		t.Fatalf("itens object gave %d items: %v", len(page.Items), err)
	}
	for _, body := range []string{`null`, `{}`, `{"itens":null}`, `{"itens":[{"id":0}]}`, `{"itens":[{"id":3},{"id":3}]}`, `{"id":3}`} {
		if _, err := quoteTemplates.decodeReferenceArray([]byte(body), 0, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

// TestDeclaredCollectionsNameTheRelation keeps the observation columns of every
// declared collection on the reviewed relation name of its child table (D0079).
func TestDeclaredCollectionsNameTheRelation(t *testing.T) {
	targets, err := vocabulary.RelationTargets()
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range Registry() {
		for _, collection := range spec.Collections {
			var names []string
			for key, target := range targets {
				if target != collection.Child.TableName() {
					continue
				}
				if name, ok := vocabulary.English(key.Kind, key.Scope, key.Olist); ok {
					names = append(names, name)
				}
			}
			if len(names) != 1 || names[0] != collection.Column {
				t.Errorf("%s declares the collection %q, but its child %s has the reviewed relations %v",
					spec.TableName(), collection.Column, collection.Child.TableName(), names)
			}
		}
	}
}
