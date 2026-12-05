package replica

import (
	"encoding/json"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func TestContactTypeRows(t *testing.T) {
	for _, test := range []struct {
		name, value string
		present     bool
		count       int
		cause       string
	}{
		{name: "omitted", present: false},
		{name: "null omitted", value: "null"},
		{name: "empty clears", value: "[]", present: true},
		{name: "zero invalid", value: "0", cause: "expected an array in a child field"},
		{name: "records", value: `[{"id":7},{"id":"8"}]`, present: true, count: 2},
		{name: "duplicate", value: `[{"id":7},{"id":"7"}]`, present: true, count: 1},
		{name: "normalized object", value: `[{"id":7,"extra":{"a":1,"b":"\u0078"}},{"extra":{"b":"x","a":1},"id":"7"}]`, present: true, count: 1},
		{name: "conflicting duplicate", value: `[{"id":7,"descricao":"A"},{"id":7,"descricao":"B"}]`, cause: "conflicting duplicate reference identity"},
		{name: "distinct large numbers", value: `[{"id":7,"extra":9007199254740992},{"id":7,"extra":9007199254740993}]`, cause: "conflicting duplicate reference identity"},
		{name: "missing ID", value: `[{}]`, cause: "invalid or missing reference identity"},
		{name: "malformed ID", value: `[{"id":"bad"}]`, cause: "invalid or missing reference identity"},
		{name: "negative ID", value: `[{"id":-1}]`, cause: "invalid or missing reference identity"},
		{name: "zero", value: `[{"id":0}]`, cause: "invalid or missing reference identity"},
		{name: "invalid", value: `{}`, cause: "expected an array in a child field"},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows, present, err := ownedRows(json.RawMessage(test.value), false)
			if err == nil && present {
				var unique []json.RawMessage
				_, unique, err = uniqueReferences(rows)
				if len(unique) > 0 && string(unique[0]) != string(rows[0]) {
					t.Fatal("deduplication did not keep the first raw row")
				}
				rows = unique
				present = err == nil
			}
			if telemetry.CauseText(err) != test.cause || present != test.present || len(rows) != test.count {
				t.Fatalf("rows %v present %v error %v", rows, present, err)
			}
		})
	}
}
