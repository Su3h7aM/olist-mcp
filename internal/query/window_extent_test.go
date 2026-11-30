package query

import (
	"reflect"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestReadDateSpans(t *testing.T) {
	day := func(value string) time.Time {
		parsed, err := time.Parse(time.DateOnly, value)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	pred := func(op string, values ...string) boundPredicate {
		p := boundPredicate{Field: fieldReference{fieldDescriptor: fieldDescriptor{column: "issue_date", kind: date}}, Operator: op}
		for _, value := range values {
			p.Values = append(p.Values, day(value))
		}
		return p
	}
	relationPred := func(op string, values ...string) boundPredicate {
		p := pred(op, values...)
		p.Field.target = &selectorPlan{}
		return p
	}
	dec1, dec2, dec3 := day("2026-12-01"), day("2026-12-02"), day("2026-12-03")
	spec, _ := replica.ResourceByName("invoices")
	for _, tc := range []struct {
		name         string
		where, fixed []boundPredicate
		want         *windowQuery
	}{
		{"bounded", []boundPredicate{pred("gte", "2026-12-01"), pred("lte", "2026-12-02")}, nil, &windowQuery{"issue_date", []dateSpan{{dec1, dec3}}}},
		{"one bound", []boundPredicate{pred("gte", "2026-12-01")}, nil, nil},
		{"relation path", []boundPredicate{relationPred("gte", "2026-12-01"), relationPred("lte", "2026-12-02")}, nil, nil},
		{"fixed upper bound", []boundPredicate{pred("gte", "2026-12-01")}, []boundPredicate{pred("lte", "2026-12-02")}, &windowQuery{"issue_date", []dateSpan{{dec1, dec3}}}},
		{"intersection", []boundPredicate{pred("in", "2026-12-02", "2026-10-08", "2026-12-01", "2026-12-02"), pred("lte", "2026-12-02")}, []boundPredicate{pred("gte", "2026-12-01")}, &windowQuery{"issue_date", []dateSpan{{dec1, dec2}, {dec2, dec3}}}},
		{"disjoint", []boundPredicate{pred("eq", "2026-12-01"), pred("in", "2026-12-02")}, nil, &windowQuery{field: "issue_date"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := readPlan{Root: &selectorPlan{Where: tc.where, Fixed: map[string][]boundPredicate{accountA: tc.fixed}}}
			if got := plan.windowQuery(spec, accountA); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("date spans = %+v, want %+v", got, tc.want)
			}
		})
	}
}
