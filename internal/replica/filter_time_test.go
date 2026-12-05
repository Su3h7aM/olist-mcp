package replica

import (
	"testing"
	"time"
)

func TestUpdateFilterTime(t *testing.T) {
	resources := map[string]string{
		Orders.Name: "date", Receivables.Name: "datetime",
		Contacts.Name: "datetime", Products.Name: "datetime",
	}
	cases := []struct {
		name           string
		input          time.Time
		date, datetime string
	}{
		{"midnight", time.Date(2026, 5, 12, 1, 30, 0, 0, time.UTC), "2026-05-11", "2026-05-11 22:30:00"},
		{"month boundary", time.Date(2026, 3, 1, 2, 0, 0, 0, time.UTC), "2026-02-28", "2026-02-28 23:00:00"},
	}
	for _, spec := range Registry() {
		if spec.UpdateFilter == "" {
			continue
		}
		kind, ok := resources[spec.Name]
		if !ok {
			t.Errorf("unexpected update filter for %s", spec.Name)
			continue
		}
		delete(resources, spec.Name)
		for _, tc := range cases {
			t.Run(spec.Name+"/"+tc.name, func(t *testing.T) {
				want := tc.datetime
				if kind == "date" {
					want = tc.date
				}
				if got := spec.FormatUpdate(tc.input); got != want {
					t.Errorf("FormatUpdate(%v) = %q, want %q", tc.input, got, want)
				}
			})
		}
	}
	for name := range resources {
		t.Errorf("missing update filter for %s", name)
	}
}
