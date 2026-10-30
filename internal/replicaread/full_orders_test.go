package replicaread

import (
	"context"
	"reflect"
	"testing"
)

func TestOrdersProjection(t *testing.T) {
	db := openReaderDB(t)
	seedCatalog(t, db, "acc-a")
	r := New(db, nil)
	ctx := context.Background()
	page, err := r.Page(ctx, "acc-a", "pedidos", false, 10, 0)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("page: %#v %v", page, err)
	}
	if got, want := fieldKeys(page.Items[0].Fields), map[string]bool{"id": true, "numeroPedido": true, "situacao": true, "cliente": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("list keys: %v", got)
	}
	row, found, err := r.Record(ctx, "acc-a", "pedidos", "12", false)
	if err != nil || !found {
		t.Fatalf("record: %v %v", found, err)
	}
	if got, want := fieldKeys(row.Fields), map[string]bool{"id": true, "numeroPedido": true, "situacao": true, "cliente": true, "data": true, "valorTotalPedido": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("detail keys: %v", got)
	}
	if got := row.Fields["cliente"]; !reflect.DeepEqual(got, map[string]any{"id": int64(800)}) {
		t.Fatalf("reference: %#v", got)
	}
	row, found, err = r.Record(ctx, "acc-a", "pedidos", "12", true)
	if err != nil || !found {
		t.Fatalf("expanded: %v %v", found, err)
	}
	contact, ok := row.Fields["cliente"].(map[string]any)
	if !ok || contact["nome"] != "Ada" {
		t.Fatalf("expanded contact: %#v", row.Fields["cliente"])
	}
	_, found, err = r.Record(ctx, "acc-b", "pedidos", "12", false)
	if err != nil || found {
		t.Fatalf("account isolation: %v %v", found, err)
	}
}
