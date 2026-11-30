package writes

import (
	"encoding/json"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestAbsentDeletedChild(t *testing.T) {
	spec, ok := replica.ResourceByName("crm_annotations")
	if !ok {
		t.Fatal("CRM annotations are absent from the replica registry")
	}
	target := refreshTarget{refreshRoute: refreshRoute{spec: spec}, path: "/crm/assuntos/2/anotacoes", mutationPath: "/crm/assuntos/2/anotacoes/3"}
	page := replica.ListPage{Items: []json.RawMessage{json.RawMessage(`{"id":4}`)}}
	if id := absentDeletedChild(target, page); id != 3 {
		t.Fatalf("absent child ID = %d, want 3", id)
	}
	page.Items = append(page.Items, json.RawMessage(`{"id":3}`))
	if id := absentDeletedChild(target, page); id != 0 {
		t.Fatalf("present child was marked absent, ID %d", id)
	}
	target.mutationPath += "/another-collection/4"
	if id := absentDeletedChild(target, replica.ListPage{}); id != 0 {
		t.Fatalf("descendant mutation was treated as a child deletion, ID %d", id)
	}
}
