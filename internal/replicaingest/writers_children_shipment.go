package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// WriteShipmentLabels stores only documented URL metadata for the requested scope.
func WriteShipmentLabels(ctx context.Context, db *sql.DB, account string, groupID, shipmentID int64, raw json.RawMessage, now time.Time) (Result, error) {
	if account == "" || groupID <= 0 || shipmentID < 0 {
		return Result{}, fmt.Errorf("replicaingest: account and shipment group required")
	}
	var payload struct {
		URLs []string `json:"urls"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Result{}, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO shipment_groups(account_id,id,is_stub,synced_at) VALUES(?,?,1,?)`, account, groupID, nowText(now)); err != nil {
		return Result{}, err
	}
	if shipmentID == 0 {
		if _, err = tx.ExecContext(ctx, `DELETE FROM shipment_group_labels WHERE account_id=? AND shipment_group_id=?`, account, groupID); err != nil {
			return Result{}, err
		}
		for i, url := range payload.URLs {
			if _, err = tx.ExecContext(ctx, `INSERT INTO shipment_group_labels(account_id,shipment_group_id,position,url) VALUES(?,?,?,?)`, account, groupID, i, url); err != nil {
				return Result{}, err
			}
		}
	} else {
		if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO shipment_items(account_id,group_id,expedition_id) VALUES(?,?,?)`, account, groupID, shipmentID); err != nil {
			return Result{}, err
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM shipment_labels WHERE account_id=? AND shipment_group_id=? AND shipment_id=?`, account, groupID, shipmentID); err != nil {
			return Result{}, err
		}
		for i, url := range payload.URLs {
			if _, err = tx.ExecContext(ctx, `INSERT INTO shipment_labels(account_id,shipment_group_id,shipment_id,position,url) VALUES(?,?,?,?,?)`, account, groupID, shipmentID, i, url); err != nil {
				return Result{}, err
			}
		}
	}
	return Result{}, tx.Commit()
}
