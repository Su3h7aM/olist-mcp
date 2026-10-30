package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

type childComponent struct {
	Produto struct {
		ID        *int64  `json:"id"`
		SKU       *string `json:"sku"`
		Descricao *string `json:"descricao"`
		Tipo      *string `json:"tipo"`
	} `json:"produto"`
	Quantidade *float64 `json:"quantidade"`
}

// WriteProductComponents replaces the documented kit or manufactured-product components.
func WriteProductComponents(ctx context.Context, db *sql.DB, account string, productID int64, raw json.RawMessage, production bool, now time.Time) (Result, error) {
	if account == "" || productID <= 0 {
		return Result{}, fmt.Errorf("replicaingest: account and product id required")
	}
	var items []childComponent
	var steps []string
	if production {
		var response struct {
			Produtos []childComponent `json:"produtos"`
			Etapas   []string         `json:"etapas"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return Result{}, err
		}
		items, steps = response.Produtos, response.Etapas
	} else if err := json.Unmarshal(raw, &items); err != nil {
		return Result{}, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	if err = ensureStubs(ctx, tx, account, []Stub{{Table: "products", ID: productID}}, nowText(now)); err != nil {
		return Result{}, err
	}
	table := "product_kit_items"
	if production {
		table = "product_production_items"
	}
	if err = deleteChildren(ctx, tx, account, table, "product_id", productID); err != nil {
		return Result{}, err
	}
	for position, item := range items {
		if item.Produto.ID != nil {
			if *item.Produto.ID <= 0 {
				return Result{}, fmt.Errorf("replicaingest: invalid component id")
			}
			texts := map[string]string{}
			if item.Produto.SKU != nil {
				texts["sku"] = *item.Produto.SKU
			}
			if item.Produto.Descricao != nil {
				texts["descricao"] = *item.Produto.Descricao
			}
			if err = ensureStubs(ctx, tx, account, []Stub{{Table: "products", ID: *item.Produto.ID, Texts: texts}}, nowText(now)); err != nil {
				return Result{}, err
			}
		}
		query := `INSERT INTO ` + table + `(account_id,product_id,position,component_product_id,component_sku,component_descricao,component_tipo,quantidade) VALUES(?,?,?,?,?,?,?,?)`
		if _, err = tx.ExecContext(ctx, query, account, productID, position, item.Produto.ID, item.Produto.SKU, item.Produto.Descricao, item.Produto.Tipo, item.Quantidade); err != nil {
			return Result{}, err
		}
	}
	if production {
		if err = deleteChildren(ctx, tx, account, "product_production_steps", "product_id", productID); err != nil {
			return Result{}, err
		}
		for pos, step := range steps {
			if _, err = tx.ExecContext(ctx, `INSERT INTO product_production_steps(account_id,product_id,position,etapa) VALUES(?,?,?,?)`, account, productID, pos, step); err != nil {
				return Result{}, err
			}
		}
	}
	return Result{}, tx.Commit()
}
