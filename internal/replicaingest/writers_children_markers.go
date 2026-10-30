package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// WriteDocumentMarkers replaces the documented description-only marker list.
func WriteDocumentMarkers(ctx context.Context, db *sql.DB, account string, parentID int64, kind string, raw json.RawMessage) (Result, error) {
	if account == "" || parentID <= 0 {
		return Result{}, fmt.Errorf("replicaingest: account and parent id required")
	}
	table, column := "", ""
	switch kind {
	case "invoice":
		table, column = "invoice_markers", "invoice_id"
	case "order":
		table, column = "order_markers", "order_id"
	case "purchase":
		table, column = "purchase_order_markers", "order_id"
	default:
		return Result{}, fmt.Errorf("replicaingest: invalid marker kind")
	}
	var markers []struct {
		Descricao *string `json:"descricao"`
	}
	if err := json.Unmarshal(raw, &markers); err != nil {
		return Result{}, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	if err = deleteChildren(ctx, tx, account, table, column, parentID); err != nil {
		return Result{}, err
	}
	query := `INSERT INTO ` + table + `(account_id,` + column + `,position,descricao) VALUES(?,?,?,?)`
	for i, marker := range markers {
		if _, err = tx.ExecContext(ctx, query, account, parentID, i, marker.Descricao); err != nil {
			return Result{}, err
		}
	}
	return Result{}, tx.Commit()
}
