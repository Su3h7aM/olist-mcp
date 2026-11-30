package replica

import "testing"

func TestDecodeReceiptCollection(t *testing.T) {
	body := []byte(`[{"id":100,"data":"2026-01-02","idConta":"42","tipo":1,"valorPago":12.34,"valorTaxa":0.10,"valorJuro":0.20,"valorDesconto":0.30,"valorAcrescimo":0.40}]`)
	page, whole, err := decodeReceiptCollection(body)
	if err != nil || !whole || len(page.Items) != 1 || page.Page.Total != 1 {
		t.Fatalf("decode receipt array: whole=%t items=%d total=%d err=%v", whole, len(page.Items), page.Page.Total, err)
	}
	if page, whole, err := decodeReceiptCollection([]byte(`[]`)); err != nil || !whole || len(page.Items) != 0 {
		t.Fatalf("decode empty receipt array: %+v whole=%t err=%v", page, whole, err)
	}
	// The contract documents an array; a page object and an undocumented key
	// are read too (0109 rules 1 and 4).
	for _, body := range []string{`{"itens":[]}`, `[{"id":100,"extra":true}]`} {
		if _, whole, err := decodeReceiptCollection([]byte(body)); err != nil || !whole {
			t.Errorf("refused %s: whole=%t %v", body, whole, err)
		}
	}
	// A page that does not prove the whole collection is stored, never reconciled.
	for name, body := range map[string]string{
		"total null":     `{"itens":[{"id":100}],"paginacao":{"limit":1,"offset":1,"total":null}}`,
		"offset 1":       `{"itens":[{"id":100}],"paginacao":{"limit":1,"offset":1,"total":2}}`,
		"short of total": `{"itens":[{"id":100}],"paginacao":{"limit":1,"offset":0,"total":3}}`,
		"no offset":      `{"itens":[{"id":100}],"paginacao":{"total":1}}`,
	} {
		t.Run(name, func(t *testing.T) {
			page, whole, err := decodeReceiptCollection([]byte(body))
			if err != nil || whole || len(page.Items) != 1 {
				t.Fatalf("partial page: whole=%t items=%d err=%v", whole, len(page.Items), err)
			}
		})
	}
	if _, whole, err := decodeReceiptCollection([]byte(`{"itens":[{"id":100}],"paginacao":{"limit":1,"offset":0,"total":1}}`)); err != nil || !whole {
		t.Errorf("one full page is not whole: %t, %v", whole, err)
	}
	// A null or absent collection is no observation: it proves nothing, so the
	// store keeps the rows it holds.
	for name, body := range map[string]string{
		"null items":               `{"itens":null,"paginacao":{"offset":0,"total":0}}`,
		"absent items":             `{"paginacao":{"limit":1,"offset":0,"total":0}}`,
		"null items no pagination": `{"itens":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			page, whole, err := decodeReceiptCollection([]byte(body))
			if err != nil || whole || len(page.Items) != 0 {
				t.Fatalf("null collection: whole=%t items=%d err=%v", whole, len(page.Items), err)
			}
		})
	}
	// A null route body is no observation at all.
	for _, body := range []string{`null`, ``, `  `} {
		if page, whole, err := decodeReceiptCollection([]byte(body)); err != nil || whole || len(page.Items) != 0 {
			t.Errorf("null route body %q: page %+v whole %t err %v", body, page, whole, err)
		}
	}
	// A paged object that does not prove the whole collection never reconciles.
	for name, body := range map[string]string{
		"object page":  `{"itens":{"id":100},"paginacao":{"offset":1,"total":3}}`,
		"object short": `{"itens":{"id":100},"paginacao":{"offset":0,"total":3}}`,
	} {
		t.Run(name, func(t *testing.T) {
			page, whole, err := decodeReceiptCollection([]byte(body))
			if err != nil || whole || len(page.Items) != 1 {
				t.Fatalf("page %+v whole %t err %v", page, whole, err)
			}
		})
	}
	for name, body := range map[string]string{
		"duplicate":  `[{"id":100},{"id":100}]`,
		"missing id": `[{"data":"2026-01-02"}]`,
		"bad total":  `{"itens":[],"paginacao":{"total":"many"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := decodeReceiptCollection([]byte(body)); err == nil {
				t.Fatal("invalid receipt collection was accepted")
			}
		})
	}
}

func TestValidateReceiptParent(t *testing.T) {
	for _, test := range []struct {
		name string
		f    fields
		want bool
	}{
		{name: "absent", f: fields{}, want: true},
		{name: "matching", f: fields{"idConta": []byte(`"42"`)}, want: true},
		{name: "different", f: fields{"idConta": []byte(`"41"`)}},
		{name: "number", f: fields{"idConta": []byte(`42`)}},
		{name: "null", f: fields{"idConta": []byte(`null`)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validateReceiptParent(test.f, 42)
			if (err == nil) != test.want {
				t.Fatalf("validate parent: err=%v, want accepted=%t", err, test.want)
			}
		})
	}
}

func TestReceiptRegistry(t *testing.T) {
	for _, test := range []struct {
		resource  Resource
		parent    Resource
		operation string
		parentKey string
	}{
		{ReceivableReceipts, Receivables, GetReceivableReceipts, "receivable_id"},
		{PayableReceipts, Payables, GetPayableReceipts, "payable_id"},
	} {
		spec, ok := ResourceByName(test.resource.Name)
		if !ok || spec.Parent != test.parent || spec.ListOperation != "" || spec.Detail.Operation != test.operation || spec.Detail.Store == nil || spec.Detail.StoreChild == nil {
			t.Fatalf("receipt registry entry %s is incomplete: %+v", test.resource.Name, spec)
		}
		if len(spec.Relations) != 1 || spec.Relations[0].Column != test.parentKey || spec.Relations[0].Target != test.parent {
			t.Fatalf("receipt registry relations %s: %+v", test.resource.Name, spec.Relations)
		}
	}
}
