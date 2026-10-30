package replicaingest

import (
	"context"
	"encoding/json"
	"testing"
)

func TestWriteProductComponents(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name       string
		production bool
		body       string
		table      string
	}{
		{"kit", false, `[{"produto":{"id":8,"sku":"C","descricao":"Component","tipo":"P"},"quantidade":2}]`, "product_kit_items"},
		{"production", true, `{"produtos":[{"produto":{"id":8,"sku":"C","descricao":"Component","tipo":"S"},"quantidade":3}],"etapas":["Cut"]}`, "product_production_items"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := WriteProductComponents(ctx, db, "acc-a", 1, json.RawMessage(tc.body), tc.production, testNow); err != nil {
				t.Fatal(err)
			}
			var sku, descricao, tipo string
			var quantity float64
			if err := db.QueryRow(`SELECT component_sku,component_descricao,component_tipo,quantidade FROM `+tc.table+` WHERE account_id='acc-a' AND product_id=1`).Scan(&sku, &descricao, &tipo, &quantity); err != nil {
				t.Fatal(err)
			}
			if sku != "C" || descricao != "Component" || (tipo != "P" && tipo != "S") || quantity == 0 {
				t.Fatal("incorrect component")
			}
			if count(t, db, `SELECT count(*) FROM products WHERE account_id='acc-a' AND id=8 AND is_stub=1`) != 1 {
				t.Fatal("missing component stub")
			}
		})
	}
	if count(t, db, `SELECT count(*) FROM product_production_steps WHERE account_id='acc-a' AND product_id=1 AND etapa='Cut'`) != 1 {
		t.Fatal("missing production step")
	}
}
