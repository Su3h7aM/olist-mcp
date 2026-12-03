package admin

import (
	"maps"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func levelsOf(t *testing.T, ids []string) map[Level]int {
	t.Helper()
	count := map[Level]int{}
	for _, id := range ids {
		scope := catalog.ParseScope(id)
		if !scope.Offered() {
			t.Fatalf("%s cannot be granted", id)
		}
		count[scope.Capability]++
	}
	return count
}

func TestResourcesGroupTheCatalog(t *testing.T) {
	resources := Resources()
	var total int
	for i, resource := range resources {
		total += len(resource.Operations)
		if i > 0 && resource.Name == resources[i-1].Name {
			t.Errorf("resource %q appears twice", resource.Name)
		}
		for _, op := range resource.Operations {
			if op.Scope().Module != resource.ID {
				t.Errorf("%s is under %q", op.ID, resource.Name)
			}
		}
	}
	if total != len(catalog.Operations()) {
		t.Fatalf("resources hold %d operations, want %d", total, len(catalog.Operations()))
	}
}

func TestEveryModuleCapsTheLevel(t *testing.T) {
	if got := EveryModule(""); got != nil {
		t.Errorf("no access = %v", got)
	}
	for _, level := range []Level{LevelRead, LevelWrite, LevelDelete} {
		got := EveryModule(level)
		var offered int
		for _, module := range catalog.Modules() {
			if len(catalog.OfferedLevels(module)) > 0 {
				offered++
			}
		}
		if len(got) != offered {
			t.Fatalf("%s covers %d modules, want %d", level, len(got), offered)
		}
		counts := levelsOf(t, got)
		for higher := range counts {
			if !level.Includes(higher) {
				t.Errorf("%s gives a module %s", level, higher)
			}
		}
	}
	if got := EveryModule(LevelDelete); !slices.Contains(got, "shipping.insert_edit") || !slices.Contains(got, "users.read") {
		t.Errorf("modules without delete = %v", got)
	}
}

func TestIncludedExpandsEachLevel(t *testing.T) {
	got := Included([]storage.ModuleGrant{{Module: "orders", Level: LevelDelete}, {Module: "shipping", Level: LevelWrite}, {Module: "gone", Level: LevelRead}})
	want := map[string]bool{"orders.read": true, "orders.insert_edit": true, "orders.delete": true, "shipping.read": true, "shipping.insert_edit": true}
	if !maps.Equal(got, want) {
		t.Fatalf("included = %v, want %v", got, want)
	}
}

func TestAccessSummarizesByResource(t *testing.T) {
	chosen := map[string]bool{"orders.read": true, "orders.insert_edit": true, "gone.read": true}
	reads := Access(Resources(), chosen, LevelRead)
	if len(reads) != 1 || reads[0].Resource != "Orders" || len(reads[0].Granted) != 3 {
		t.Fatalf("reads = %+v", reads)
	}
	if deletes := Access(Resources(), chosen, LevelDelete); deletes != nil {
		t.Fatalf("deletes = %+v", deletes)
	}
}

func TestSameAccess(t *testing.T) {
	grant := func(id string, values ...string) storage.ModuleGrant {
		g := storage.ModuleGrant{Module: id, Level: catalog.Read}
		if len(values) > 0 {
			g.FixedFilters = map[string]map[string][]string{receivables: {"situacao": values}}
		}
		return g
	}
	base := []storage.ModuleGrant{grant("a", "pago"), grant("b")}
	if !SameAccess(base, []storage.ModuleGrant{grant("b"), grant("a", "pago")}) {
		t.Error("the order of the grants changes the access")
	}
	for name, other := range map[string][]storage.ModuleGrant{
		"fewer operations": {grant("a", "pago")},
		"other operation":  {grant("a", "pago"), grant("c")},
		"other filter":     {grant("a", "aberto"), grant("b")},
		"no filter":        {grant("a"), grant("b")},
		"other level":      {grant("a", "pago"), {Module: "b", Level: catalog.Delete}},
	} {
		if SameAccess(base, other) {
			t.Errorf("%s counts as the same access", name)
		}
	}
}
