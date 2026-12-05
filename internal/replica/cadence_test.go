package replica

import (
	"testing"
	"time"
)

var cadencePresets = map[Cadence]string{
	cadenceChanges:   "changes",
	cadenceOpen:      "open",
	cadenceDocuments: "documents",
	cadenceReference: "reference",
	cadenceWalk:      "walk",
}

// A new synced resource must get an explicit class here.
var resourceClasses = map[string]string{
	"orders": "changes", "receivables": "changes", "contacts": "changes", "products": "changes",
	"payables": "open", "stock_items": "open",
	"invoices": "documents", "cash_entries": "documents", "quotes": "documents", "purchase_orders": "documents",
	"service_orders": "documents", "bank_statements": "documents", "shipments": "documents",
	"picking_orders": "documents", "crm_subjects": "documents",
	"sellers": "reference", "deposits": "reference", "financial_accounts": "reference", "bank_accounts": "reference",
	"revenue_expense_categories": "reference", "intermediaries": "reference", "users": "reference",
	"services": "reference", "company_details": "reference", "crm_stages": "reference",
	"quote_templates": "reference", "contact_types": "reference", "payment_types": "reference",
	"receiving_methods": "reference", "payment_methods": "reference", "shipping_methods": "reference",
	"brands": "reference", "product_categories": "reference", "tag_groups": "reference", "tags": "reference",
	"price_lists": "reference",
	"crm_actions": "walk", "crm_annotations": "walk",
}

func TestCadencePresetsKeepInvariants(t *testing.T) {
	if len(cadencePresets) != 5 {
		t.Fatalf("presets are not distinct: %d", len(cadencePresets))
	}
	for cadence, name := range cadencePresets {
		if cadence.List <= 0 || cadence.Fresh < 2*cadence.List {
			t.Errorf("preset %s: list %s, fresh %s, want fresh >= 2 x list > 0", name, cadence.List, cadence.Fresh)
		}
		if cadence.Full != 0 && cadence.Full <= cadence.List {
			t.Errorf("preset %s: full %s is not longer than list %s", name, cadence.Full, cadence.List)
		}
	}
}

func TestEverySyncedResourceHasACadenceClass(t *testing.T) {
	seen := map[string]bool{}
	for _, spec := range registry {
		if spec.ListOperation == "" {
			if spec.Cadence != (Cadence{}) {
				t.Errorf("resource %s has no list but has a cadence", spec.Name)
			}
			continue
		}
		seen[spec.Name] = true
		class, ok := cadencePresets[spec.Cadence]
		if !ok {
			t.Errorf("resource %s has a cadence that is not a preset: %+v", spec.Name, spec.Cadence)
			continue
		}
		if want := resourceClasses[spec.Name]; class != want {
			t.Errorf("resource %s has class %q, want %q", spec.Name, class, want)
		}
		if filtered := spec.UpdateFilter != ""; filtered != (spec.Cadence.Full > 0) {
			t.Errorf("resource %s: update filter %q with full %s", spec.Name, spec.UpdateFilter, spec.Cadence.Full)
		}
	}
	for name := range resourceClasses {
		if !seen[name] {
			t.Errorf("class table names %s, which is not a synced resource", name)
		}
	}
}

func TestCadenceSchedule(t *testing.T) {
	completed := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if got := cadenceDocuments.NextList(completed); !got.Equal(completed.Add(6 * time.Hour)) {
		t.Errorf("next document list = %s", got)
	}
	if got := cadenceChanges.NextList(completed); !got.Equal(completed.Add(15 * time.Minute)) {
		t.Errorf("next change list = %s", got)
	}
	for _, test := range []struct {
		name     string
		cadence  Cadence
		lastFull time.Time
		full     bool
	}{
		{"no full sweep yet", cadenceChanges, time.Time{}, true},
		{"full sweep is recent", cadenceChanges, completed.Add(-cadenceChanges.Full + time.Second), false},
		{"full sweep is due", cadenceChanges, completed.Add(-cadenceChanges.Full), true},
		{"every run is full", cadenceOpen, completed, true},
	} {
		if got := test.cadence.FullDue(test.lastFull, completed); got != test.full {
			t.Errorf("%s: full due %t, want %t", test.name, got, test.full)
		}
	}
}

func TestFreshnessUsesCadenceFresh(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	observedAt := now.Add(-5 * time.Minute)
	for _, test := range []struct {
		fresh   time.Duration
		current bool
	}{
		{fresh: 0},
		{fresh: 2 * time.Minute},
		{fresh: 5 * time.Minute, current: true},
	} {
		resource := Resource{Cadence: Cadence{List: time.Minute, Fresh: test.fresh}}
		age, current := resource.Freshness(now, &observedAt)
		if age != 5*time.Minute || current != test.current {
			t.Errorf("fresh %s: age=%s, current=%t", test.fresh, age, current)
		}
	}
	if _, current := Orders.Freshness(now, &observedAt); !current {
		t.Error("orders list observed 5 minutes ago is not current")
	}
	if _, current := (Resource{}).Freshness(now, nil); current {
		t.Error("a list with no observation is current")
	}
}

func TestRefreshesDetailsRequiresStoreAndRound(t *testing.T) {
	orders, _ := ResourceByName(Orders.Name)
	for _, test := range []struct {
		name      string
		store     bool
		round     time.Duration
		refreshes bool
	}{
		{name: "store and positive round", store: true, round: time.Hour, refreshes: true},
		{name: "store and zero round", store: true},
		{name: "store and negative round", store: true, round: -time.Hour},
		{name: "positive round without a store", round: time.Hour},
		{name: "no store or round"},
	} {
		t.Run(test.name, func(t *testing.T) {
			spec := orders
			if !test.store {
				spec.Detail.Store = nil
			}
			spec.Cadence.DetailRound = test.round
			if got := spec.RefreshesDetails(); got != test.refreshes {
				t.Errorf("refreshes details = %t, want %t", got, test.refreshes)
			}
		})
	}
}
