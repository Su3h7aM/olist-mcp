package replica

import (
	"slices"
	"strings"
	"testing"
)

func TestCodeLookups(t *testing.T) {
	for _, lookup := range CodeLookups() {
		codes := lookup.Codes()
		if len(codes) == 0 {
			t.Errorf("%s has no codes", lookup.Table)
		}
		for _, code := range codes {
			if code.Slug == "" || code.Label == "" || strings.HasPrefix(code.Slug, unknownCodePrefix) {
				t.Errorf("%s has an invalid row %+v", lookup.Table, code)
			}
		}
	}
}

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
				if len(lookup.scopes) == 1 && !slices.Equal(got, want) {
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

func TestCodeSlugKeepsAnUnreviewedIntegerCode(t *testing.T) {
	field := codeSlug(invoiceStatusCodes, typedField{column: "status", detailPath: "situacao", enum: invoiceStatusCodes.scopes[0]})
	sql := payloadValue(field, field.detailPath)
	for _, part := range []string{`"6":"authorized"`, olistCodeRule, "'" + unknownCodePrefix + "'||("} {
		if !strings.Contains(sql, part) {
			t.Errorf("projection %s lacks %s", sql, part)
		}
	}
	if field.lookup != invoiceStatusCodes.Table {
		t.Errorf("lookup = %q", field.lookup)
	}
}
