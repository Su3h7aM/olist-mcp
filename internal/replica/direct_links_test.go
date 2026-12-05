package replica

import (
	"encoding/json"
	"testing"
)

func TestContactTypeRows(t *testing.T) {
	for _, test := range []struct {
		name, value string
		present     bool
		count       int
		bad         bool
	}{
		{name: "omitted", present: false},
		{name: "null omitted", value: "null"},
		{name: "empty clears", value: "[]", present: true},
		{name: "zero invalid", value: "0", bad: true},
		{name: "records", value: `[{"id":7},{"id":"8"}]`, present: true, count: 2},
		{name: "duplicate", value: `[{"id":7},{"id":"7"}]`, bad: true},
		{name: "zero", value: `[{"id":0}]`, bad: true},
		{name: "invalid", value: `{}`, bad: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			rows, present, err := ownedRows(json.RawMessage(test.value), false)
			if err == nil && present {
				_, err = uniqueReferences(rows)
				if err != nil {
					rows = nil
					present = false
				}
			}
			if (err != nil) != test.bad || present != test.present || len(rows) != test.count {
				t.Fatalf("rows %v present %v error %v", rows, present, err)
			}
		})
	}
}
