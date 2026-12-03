package admin

import (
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

// A bulk choice of one level never brings an operation of another level.
func TestBulkChangeKeepsLevelsApart(t *testing.T) {
	resources := Resources()
	grantable := map[Level]int{}
	for _, resource := range resources {
		for _, level := range []Level{LevelRead, LevelWrite, LevelDelete} {
			if len(resource.Grantable(level)) > 0 {
				grantable[level]++
			}
		}
	}
	if grantable[LevelRead] == 0 || grantable[LevelWrite] == 0 || grantable[LevelDelete] == 0 {
		t.Fatalf("grantable = %v", grantable)
	}
	for _, level := range []Level{LevelRead, LevelWrite, LevelDelete} {
		got := levelsOf(t, BulkChange{Mode: BulkSelect, Levels: []Level{level}}.Apply(resources, nil))
		if len(got) != 1 || got[level] != grantable[level] {
			t.Errorf("select %s = %v, want %d", level, got, grantable[level])
		}
	}
	everything := BulkChange{Mode: BulkSelect, Levels: []Level{LevelRead, LevelWrite, LevelDelete}}.Apply(resources, nil)
	readsOnly := BulkChange{Mode: BulkClear, Levels: []Level{LevelWrite, LevelDelete}}.Apply(resources, everything)
	if got := levelsOf(t, readsOnly); len(got) != 1 || got[LevelRead] != grantable[LevelRead] {
		t.Errorf("no changes = %v", got)
	}
}

func TestBulkChangeOfOneResource(t *testing.T) {
	resources := Resources()
	toggle := BulkChange{Mode: BulkToggle, Levels: []Level{LevelRead}, Resource: "orders"}
	other := "products:read"
	full := toggle.Apply(resources, []string{other})
	if want := []string{"orders:read", other}; !slices.Equal(full, want) {
		t.Fatalf("toggle adds the scope: %v, want %v", full, want)
	}
	if got := toggle.Apply(resources, full); !slices.Equal(got, []string{other}) {
		t.Fatalf("toggle removes the scope: %v", got)
	}
}

func TestBulkChangeFormValue(t *testing.T) {
	change := BulkChange{Mode: BulkClear, Levels: []Level{LevelWrite, LevelDelete}, Resource: "receivables"}
	got, ok := ParseBulkChange(change.String())
	if !ok || got.Mode != change.Mode || got.Resource != change.Resource || !slices.Equal(got.Levels, change.Levels) {
		t.Fatalf("parse %q = %+v %v", change.String(), got, ok)
	}
	for _, value := range []string{"", "accounts", "select:read", "drop:read:", "select:admin:", "select::"} {
		if _, ok := ParseBulkChange(value); ok {
			t.Errorf("parsed %q", value)
		}
	}
}

func TestAccessSummarizesByResource(t *testing.T) {
	chosen := map[string]bool{"orders:read": true, "orders:insert_edit": true, "gone:read": true}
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
		g := storage.ModuleGrant{Scope: catalog.Scope{Module: id, Capability: catalog.Read}}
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
	} {
		if SameAccess(base, other) {
			t.Errorf("%s counts as the same access", name)
		}
	}
}
