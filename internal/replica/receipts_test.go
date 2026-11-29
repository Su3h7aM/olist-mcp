package replica

import "testing"

func TestDecodeReceiptArray(t *testing.T) {
	body := []byte(`[{"id":100,"data":"2026-01-02","idConta":"42","tipo":1,"valorPago":12.34,"valorTaxa":0.10,"valorJuro":0.20,"valorDesconto":0.30,"valorAcrescimo":0.40}]`)
	page, err := decodeReceiptArray(body)
	if err != nil || len(page.Items) != 1 || page.Page.Total != 1 {
		t.Fatalf("decode receipt array: items=%d total=%d err=%v", len(page.Items), page.Page.Total, err)
	}
	if _, err := decodeReceiptArray([]byte(`[]`)); err != nil {
		t.Fatalf("decode empty receipt array: %v", err)
	}
	for name, body := range map[string]string{
		"object":     `{"itens":[]}`,
		"null":       `null`,
		"duplicate":  `[{"id":100},{"id":100}]`,
		"missing id": `[{"data":"2026-01-02"}]`,
		"unknown":    `[{"id":100,"extra":true}]`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeReceiptArray([]byte(body)); err == nil {
				t.Fatal("invalid receipt array was accepted")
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
