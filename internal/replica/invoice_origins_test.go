package replica

import (
	"encoding/json"
	"testing"
)

func TestInvoiceOriginValues(t *testing.T) {
	text := func(s string) *string { return &s }
	tests := []struct {
		name, raw        string
		kind, id         *string
		wantKind, wantID *string
		invalid          bool
	}{
		{"omitted", "", text("venda"), text("42"), text("venda"), text("42"), false},
		{"partial", `{"tipo":"pedido_compra"}`, text("venda"), text("42"), text("pedido_compra"), nil, false},
		{"clear id", `{"id":null}`, text("venda"), text("42"), nil, nil, false},
		{"clear object", `null`, text("venda"), text("42"), nil, nil, false},
		{"unknown", `{"tipo":"future","id":"not-a-number"}`, nil, nil, text("future"), text("not-a-number"), false},
		{"invalid", `[]`, nil, nil, nil, nil, true},
	}
	equal := func(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var raw json.RawMessage
			if test.raw != "" {
				raw = json.RawMessage(test.raw)
			}
			kind, id, err := invoiceOriginValues(raw, test.kind, test.id)
			if (err != nil) != test.invalid || !equal(kind, test.wantKind) || !equal(id, test.wantID) {
				t.Fatalf("got %v, %v, %v", kind, id, err)
			}
		})
	}
}
