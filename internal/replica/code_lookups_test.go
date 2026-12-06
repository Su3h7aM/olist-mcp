package replica

import (
	"slices"
	"strings"
	"testing"
)

// Each column of a lookup reads its list and detail scopes. A code that differs
// from the seed in one of them would break the foreign key.
func TestCodeColumnScopesMatchTheirLookup(t *testing.T) {
	lookups := make(map[string]CodeLookup)
	for _, lookup := range CodeLookups() {
		lookups[lookup.Table] = lookup
	}
	used := make(map[string]bool)
	for _, spec := range Registry() {
		for _, field := range spec.typedFields {
			if field.lookup == "" {
				continue
			}
			lookup, ok := lookups[field.lookup]
			if !ok {
				t.Errorf("%s.%s names the unlisted lookup %s", spec.Name, field.column, field.lookup)
				continue
			}
			used[field.lookup] = true
			for _, scope := range []string{field.enum, field.listEnum} {
				if scope == "" {
					continue
				}
				want := lookup.Codes()
				got := codeLookup(field.lookup, scope).Codes()
				if field.lookup != paymentFormCodes.Table && !slices.Equal(got, want) {
					t.Errorf("%s.%s: scope %s gives %+v, lookup holds %+v", spec.Name, field.column, scope, got, want)
				}
				for _, code := range got {
					if !slices.Contains(want, code) {
						t.Errorf("%s.%s: scope %s has code %+v missing from the lookup", spec.Name, field.column, scope, code)
					}
				}
			}
		}
	}
	for table := range lookups {
		if !used[table] {
			t.Errorf("no column refers to %s", table)
		}
	}
}

func TestLookupProjectionsNormalizeMissingCodes(t *testing.T) {
	cases := []struct {
		name  string
		field typedField
		want  string
	}{
		{"blank text", personTypeCodes.textField(typedField{detailPath: "value"}), "btrim("},
		{"tax zero", taxRegimeCodes.field(typedField{detailPath: "value", cast: "bigint"}), ",0)"},
		{"marital zero", maritalStatusCodes.field(typedField{detailPath: "value", cast: "bigint"}), ",0)"},
		{"freight", freightPayerCodes.textField(typedField{detailPath: "value"}), "replica.freight_payer_code("},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := payloadValue(tc.field, "value"); !strings.Contains(got, tc.want) {
				t.Fatalf("projection = %s, want %s", got, tc.want)
			}
		})
	}
	for _, lookup := range []CodeLookup{orderStatusCodes, paymentFormCodes, contactProfileCodes} {
		field := lookup.integerField(typedField{detailPath: "value"})
		if got := payloadValue(field, "value"); strings.Contains(got, ",0)") {
			t.Errorf("%s removes valid zero: %s", lookup.Table, got)
		}
	}
}
