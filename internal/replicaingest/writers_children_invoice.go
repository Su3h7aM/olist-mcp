package replicaingest

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// WriteInvoiceLink stores the invoice link without logging it.
func WriteInvoiceLink(ctx context.Context, db *sql.DB, account string, invoiceID int64, raw json.RawMessage, now time.Time) (Result, error) {
	if account == "" || invoiceID <= 0 {
		return Result{}, fmt.Errorf("replicaingest: account and invoice id required")
	}
	var payload struct {
		Link *string `json:"link"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return Result{}, err
	}
	tx, err := beginTx(ctx, db)
	if err != nil {
		return Result{}, err
	}
	defer tx.Rollback()
	if err = ensureStubs(ctx, tx, account, []Stub{{Table: "invoices", ID: invoiceID}}, nowText(now)); err != nil {
		return Result{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE invoices SET link=? WHERE account_id=? AND id=?`, payload.Link, account, invoiceID); err != nil {
		return Result{}, err
	}
	return Result{}, tx.Commit()
}
