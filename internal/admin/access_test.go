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
		op, ok := catalog.ByID(id)
		if !ok || Ungrantable(op) != "" {
			t.Fatalf("%s cannot be granted", id)
		}
		count[LevelOf(op)]++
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
		blocked := false
		for _, op := range resource.Operations {
			if op.Tag != resource.Name {
				t.Errorf("%s is under %q", op.ID, resource.Name)
			}
			if Ungrantable(op) != "" {
				blocked = true
			} else if blocked {
				t.Errorf("%q lists %s after an operation that cannot be granted", resource.Name, op.ID)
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
			grantable[level] += len(resource.Grantable(level))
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
	toggle := BulkChange{Mode: BulkToggle, Levels: []Level{LevelRead}, Resource: "Pedidos"}
	other := "ListarProdutosAction"
	partial := []string{other, "ObterPedidoAction"}
	full := toggle.Apply(resources, partial)
	want := []string{"ListarPedidosAction", other, "ObterMarcadoresPedidoAction", "ObterPedidoAction"}
	slices.Sort(want)
	if !slices.Equal(full, want) {
		t.Fatalf("toggle of a partial resource = %v, want %v", full, want)
	}
	if got := toggle.Apply(resources, full); !slices.Equal(got, []string{other}) {
		t.Fatalf("toggle of a full resource = %v", got)
	}
}

func TestBulkChangeFormValue(t *testing.T) {
	change := BulkChange{Mode: BulkClear, Levels: []Level{LevelWrite, LevelDelete}, Resource: "Contas a receber"}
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
	chosen := map[string]bool{"ObterPedidoAction": true, "CriarPedidoAction": true, "Gone": true}
	reads := Access(Resources(), chosen, LevelRead)
	if len(reads) != 1 || reads[0].Resource != "Pedidos" || len(reads[0].Granted) != 1 || reads[0].Total != 3 {
		t.Fatalf("reads = %+v", reads)
	}
	if deletes := Access(Resources(), chosen, LevelDelete); deletes != nil {
		t.Fatalf("deletes = %+v", deletes)
	}
}

func TestSameAccess(t *testing.T) {
	grant := func(id string, values ...string) storage.OperationGrant {
		g := storage.OperationGrant{OperationID: id}
		if len(values) > 0 {
			g.FixedFilters = map[string][]string{"situacao": values}
		}
		return g
	}
	base := []storage.OperationGrant{grant("a", "pago"), grant("b")}
	if !SameAccess(base, []storage.OperationGrant{grant("b"), grant("a", "pago")}) {
		t.Error("the order of the grants changes the access")
	}
	for name, other := range map[string][]storage.OperationGrant{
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
