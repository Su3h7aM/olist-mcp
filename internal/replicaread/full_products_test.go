package replicaread

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

func TestProductsProjection(t *testing.T) {
	db := openReaderDB(t)
	seedCatalog(t, db, "acc-a")
	ctx := context.Background()
	_, err := replicaingest.WriteProductList(ctx, db, "acc-a", json.RawMessage(`{"id":101,"sku":"PARENT","descricao":"Parent","tipo":"S","situacao":"A"}`), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE products SET produto_pai_id = 101 WHERE account_id = ? AND id = ?", "acc-a", 100); err != nil {
		t.Fatal(err)
	}
	r := New(db, nil)
	page, err := r.Page(ctx, "acc-a", "produtos", false, 10, 0)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("page: %#v %v", page, err)
	}
	if got, want := fieldKeys(page.Items[0].Fields), map[string]bool{"id": true, "sku": true, "descricao": true, "tipo": true, "situacao": true, "unidade": true, "gtin": true, "precos": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("list keys: %v", got)
	}
	row, found, err := r.Record(ctx, "acc-a", "produtos", "100", false)
	if err != nil || !found {
		t.Fatalf("detail: %v %v", found, err)
	}
	if got, want := fieldKeys(row.Fields), map[string]bool{"id": true, "sku": true, "descricao": true, "tipo": true, "situacao": true, "unidade": true, "gtin": true, "precos": true, "produtoPai": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("detail keys: %v", got)
	}
	if got := row.Fields["produtoPai"]; !reflect.DeepEqual(got, map[string]any{"id": int64(101)}) {
		t.Fatalf("reference: %#v", got)
	}
	row, found, err = r.Record(ctx, "acc-a", "produtos", "100", true)
	if err != nil || !found {
		t.Fatalf("expanded: %v %v", found, err)
	}
	parent, ok := row.Fields["produtoPai"].(map[string]any)
	if !ok || parent["sku"] != "PARENT" {
		t.Fatalf("expanded parent: %#v", row.Fields["produtoPai"])
	}
	_, found, err = r.Record(ctx, "acc-b", "produtos", "100", false)
	if err != nil || found {
		t.Fatalf("account isolation: %v %v", found, err)
	}
}
