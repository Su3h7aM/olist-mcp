package replicasync

import "testing"

func TestAllEndpointsUnique(t *testing.T) {
	names := map[string]bool{}
	for _, endpoint := range AllEndpoints() {
		if names[endpoint.Name] {
			t.Errorf("duplicate endpoint %q", endpoint.Name)
		}
		names[endpoint.Name] = true
	}
	for _, name := range []string{"revenue_expense_categories", "shipping_methods", "payment_methods", "receipt_methods", "intermediaries", "price_lists", "purchase_order"} {
		if !names[name] {
			t.Errorf("missing endpoint %q", name)
		}
	}
}
