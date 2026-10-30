package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// WriteStockDetail stores the independently reported totals and each deposit balance.
func WriteStockDetail(ctx context.Context, db *sql.DB, account string, parentID int64, raw json.RawMessage, now time.Time) (Result, error) {
	if account == "" {
		return Result{}, fmt.Errorf("replicaingest: account id required")
	}
	var payload struct {
		ID          int64    `json:"id"`
		Nome        *string  `json:"nome"`
		Codigo      *string  `json:"codigo"`
		Unidade     *string  `json:"unidade"`
		Localizacao *string  `json:"localizacao"`
		Saldo       *float64 `json:"saldo"`
		Reservado   *float64 `json:"reservado"`
		Disponivel  *float64 `json:"disponivel"`
		Depositos   []struct {
			ID            int64    `json:"id"`
			Nome          *string  `json:"nome"`
			Desconsiderar *bool    `json:"desconsiderar"`
			Saldo         *float64 `json:"saldo"`
			Reservado     *float64 `json:"reservado"`
			Disponivel    *float64 `json:"disponivel"`
			Empresa       *string  `json:"empresa"`
		} `json:"depositos"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Result{}, err
	}
	if payload.ID != parentID || parentID <= 0 {
		return Result{}, fmt.Errorf("replicaingest: stock detail id mismatch")
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	texts := map[string]string{}
	if payload.Codigo != nil {
		texts["sku"] = *payload.Codigo
	}
	if payload.Nome != nil {
		texts["descricao"] = *payload.Nome
	}
	if err = ensureStubs(ctx, tx, account, []Stub{{Table: "products", ID: parentID, Texts: texts}}, nowText(now)); err != nil {
		return Result{}, err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO stock_totals(account_id,product_id,saldo,reservado,disponivel,synced_at) VALUES(?,?,?,?,?,?) ON CONFLICT(account_id,product_id) DO UPDATE SET saldo=excluded.saldo,reservado=excluded.reservado,disponivel=excluded.disponivel,synced_at=excluded.synced_at`, account, parentID, payload.Saldo, payload.Reservado, payload.Disponivel, nowText(now)); err != nil {
		return Result{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE products SET unidade=COALESCE(?,unidade), estoque_localizacao=COALESCE(?,estoque_localizacao) WHERE account_id=? AND id=?`, payload.Unidade, payload.Localizacao, account, parentID); err != nil {
		return Result{}, err
	}
	if err = deleteChildren(ctx, tx, account, "stock_balance", "product_id", parentID); err != nil {
		return Result{}, err
	}
	for _, d := range payload.Depositos {
		if d.ID <= 0 {
			return Result{}, fmt.Errorf("replicaingest: stock deposit id required")
		}
		names := map[string]string{}
		if d.Nome != nil {
			names["descricao"] = *d.Nome
		}
		if err = ensureStubs(ctx, tx, account, []Stub{{Table: "deposits", ID: d.ID, Texts: names}}, nowText(now)); err != nil {
			return Result{}, err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO stock_balance(account_id,product_id,deposit_id,saldo,reservado,disponivel,desconsiderar,empresa,snapshot_at) VALUES(?,?,?,?,?,?,?,?,?)`, account, parentID, d.ID, d.Saldo, d.Reservado, d.Disponivel, d.Desconsiderar, d.Empresa, nowText(now)); err != nil {
			return Result{}, err
		}
	}
	return Result{}, tx.Commit()
}
