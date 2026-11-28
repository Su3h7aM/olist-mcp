package replica

import (
	"context"
	"errors"
)

// ErrOrderSweepChanged means that the upstream list changed during pagination.
var ErrOrderSweepChanged = errors.New("order list changed during sweep")

// StartOrderSweep records a generation before fetching its pages. A complete
// read-through page can seed an account that has no sweep yet.
func StartOrderSweep(ctx context.Context, tx OrderTx, account string, revision int64, replace bool) (bool, error) {
	if err := lockOrders(ctx, tx, account); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO replica.pedido_scan AS s (account_id,revision) VALUES ($1,$2)
 ON CONFLICT (account_id) DO UPDATE SET revision=excluded.revision,ready=false WHERE $3 AND s.revision < excluded.revision`, account, revision, replace)
	return tag.RowsAffected() == 1, err
}

func CompleteOrderSweep(ctx context.Context, tx OrderTx, account string, revision, total int64, reconcile bool) error {
	if err := lockOrders(ctx, tx, account); err != nil {
		return err
	}
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM replica.pedido WHERE account_id=$1 AND scan_revision=$2 AND deleted_at IS NULL`, account, revision).Scan(&count); err != nil {
		return err
	}
	if count != total {
		return ErrOrderSweepChanged
	}
	if reconcile {
		var misplaced bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.pedido
 WHERE account_id=$1 AND scan_revision IS DISTINCT FROM $2 AND deleted_at IS NULL AND list_revision>$2)`, account, revision).Scan(&misplaced); err != nil {
			return err
		}
		if misplaced {
			return ErrOrderSweepChanged
		}
		if _, err := tx.Exec(ctx, `UPDATE replica.pedido SET missed_scans=LEAST(missed_scans+1,2),
   deleted_at=CASE WHEN missed_scans>=1 THEN statement_timestamp() ELSE NULL END,
   revision=CASE WHEN missed_scans>=1 THEN $2 ELSE revision END,
   detail_pending=false
   WHERE account_id=$1 AND scan_revision IS DISTINCT FROM $2 AND deleted_at IS NULL
   AND revision < $2 AND COALESCE(list_revision,0) < $2`, account, revision); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE replica.pedido_scan SET ready=true WHERE account_id=$1 AND revision=$2`, account, revision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrOrderSweepChanged
	}
	return nil
}
