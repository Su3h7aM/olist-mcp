package writes

import "testing"

func TestCancelledInvoiceID(t *testing.T) {
	for _, test := range []struct {
		name, page string
		id         int64
	}{
		{"match by series", `{"itens":[{"id":4,"numero":"012","serie":"1"},{"id":5,"numero":"12","serie":"2"}],"paginacao":{"limit":100,"offset":0,"total":2}}`, 5},
		{"skip malformed rows", `{"itens":[{"id":"bad","numero":"12","serie":"2"},{"id":0,"numero":"12","serie":"2"},{"id":5,"numero":"12","serie":"2"}],"paginacao":{"limit":100,"offset":0,"total":3}}`, 5},
		{"ambiguous", `{"itens":[{"id":4,"numero":"12","serie":"2"},{"id":5,"numero":"12","serie":"2"}],"paginacao":{"limit":100,"offset":0,"total":2}}`, 0},
		{"truncated", `{"itens":[{"id":5,"numero":"12","serie":"2"}],"paginacao":{"limit":100,"offset":0,"total":2}}`, 0},
		{"different number", `{"itens":[{"id":5,"numero":"13","serie":"2"}],"paginacao":{"limit":100,"offset":0,"total":1}}`, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			if id := cancelledInvoiceID([]byte(test.page), 12, "2"); id != test.id {
				t.Fatalf("invoice ID = %d, want %d", id, test.id)
			}
		})
	}
}
