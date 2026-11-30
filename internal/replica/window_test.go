package replica

import (
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

func TestWindowMappings(t *testing.T) {
	for _, spec := range Registry() {
		op, _ := catalog.ByID(spec.ListOperation)
		for _, axis := range spec.WindowMappings() {
			mapping, source, ok := spec.WindowMapping(axis.DateField)
			if !ok || source == "" || strings.Contains(source, ",") || mapping != axis || spec.Unpaginated || spec.StorePage == nil {
				t.Errorf("invalid list axis %s.%s", spec.Name, axis.DateField)
			}
			for _, parameter := range []string{axis.StartParameter, axis.EndParameter} {
				if _, ok := op.QueryParameter(parameter); !ok {
					t.Errorf("%s lacks %s", op.ID, parameter)
				}
			}
		}
	}
}

func TestMonthWindowBusinessCalendar(t *testing.T) {
	utc := time.Date(2024, time.March, 1, 2, 59, 59, 0, time.UTC)
	w := MonthWindow("date", utc)
	if !w.Valid() || w.Start.Format(time.DateOnly) != "2024-02-01" || w.End.Format(time.DateOnly) != "2024-03-01" {
		t.Fatalf("February bounds: %+v", w)
	}
	if next := MonthWindow("date", utc.Add(time.Second)); !next.Start.Equal(w.End) {
		t.Fatalf("March starts at %v", next.Start)
	}
}
