package replica

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// ErrSweepChanged means that the upstream list changed during pagination.
var ErrSweepChanged = telemetry.NewCause("list changed during sweep")

// StartSweep records a generation before fetching its pages. A complete
// read-through page can seed an account that has no sweep yet.
func (r Resource) StartSweep(ctx context.Context, tx Tx, account string, revision int64, replace bool) (bool, error) {
	if err := lockResource(ctx, tx, account); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO `+r.ScanTable()+` AS s (account_id,revision) VALUES ($1,$2)
 ON CONFLICT (account_id) DO UPDATE SET revision=excluded.revision,ready=false WHERE $3 AND s.revision < excluded.revision`, account, revision, replace)
	return tag.RowsAffected() == 1, err
}

func (r Resource) CompleteSweep(ctx context.Context, tx Tx, account string, revision, total int64, reconcile bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+r.Table()+` WHERE account_id=$1 AND scan_revision=$2 AND deleted_at IS NULL`, account, revision).Scan(&count); err != nil {
		return err
	}
	if count != total {
		return ErrSweepChanged
	}
	if reconcile {
		var misplaced bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM `+r.Table()+`
 WHERE account_id=$1 AND scan_revision IS DISTINCT FROM $2 AND deleted_at IS NULL AND list_revision>$2)`, account, revision).Scan(&misplaced); err != nil {
			return err
		}
		if misplaced {
			return ErrSweepChanged
		}
		clearPending := ""
		if r.HasDetailStage() {
			clearPending = ",detail_pending=false"
		}
		if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` SET missed_scans=LEAST(missed_scans+1,2),
   deleted_at=CASE WHEN missed_scans>=1 THEN statement_timestamp() ELSE NULL END,
   revision=CASE WHEN missed_scans>=1 THEN $2 ELSE revision END`+clearPending+`
   WHERE account_id=$1 AND scan_revision IS DISTINCT FROM $2 AND deleted_at IS NULL
   AND revision < $2 AND COALESCE(list_revision,0) < $2`, account, revision); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE `+r.ScanTable()+` SET ready=true WHERE account_id=$1 AND revision=$2`, account, revision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrSweepChanged
	}
	_, err = tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_revision) VALUES ($1,$2,$3)
 ON CONFLICT (account_id,resource) DO UPDATE SET list_revision=excluded.list_revision`, account, r.Name, revision)
	return err
}

// ReadySweep marks a sweep that walked every parent as complete. A list that
// names its parent has no account-wide rows to count, so it cannot reconcile a
// total.
func (r Resource) ReadySweep(ctx context.Context, tx Tx, account string, revision int64) error {
	tag, err := tx.Exec(ctx, `UPDATE `+r.ScanTable()+` SET ready=true WHERE account_id=$1 AND revision=$2`, account, revision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrSweepChanged
	}
	return nil
}

func (r Resource) Table() string { return pgx.Identifier{"replica", r.Name}.Sanitize() }

func (r Resource) ScanTable() string {
	return pgx.Identifier{"replica", r.Name + "_scan"}.Sanitize()
}

func (r Resource) SweepReady(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string) (bool, error) {
	var ready bool
	err := db.QueryRow(ctx, `SELECT COALESCE((SELECT ready FROM `+r.ScanTable()+` WHERE account_id=$1),false)`, account).Scan(&ready)
	return ready, err
}

func (r Resource) invalidateOrdering(ctx context.Context, tx Tx, account string, id int64, body []byte, revision int64) error {
	// Without a known sort key a changed summary can move to another position.
	_, err := tx.Exec(ctx, `UPDATE `+r.ScanTable()+` s SET ready=false
 WHERE s.account_id=$1 AND s.ready AND NOT EXISTS (
  SELECT FROM `+r.Table()+` p WHERE p.account_id=s.account_id AND p.olist_id=$2
   AND p.scan_revision=s.revision AND (p.list_item=$3 OR p.list_revision >= $4)
 )`, account, id, body, revision)
	return err
}

func (r Resource) setPosition(ctx context.Context, tx Tx, account string, id, scan, position int64, body []byte, fence string) error {
	tag, err := tx.Exec(ctx, `UPDATE `+r.Table()+` SET scan_revision=$3, list_position=$4, missed_scans=0
 WHERE account_id=$1 AND olist_id=$2 AND scan_revision IS DISTINCT FROM $3 AND list_item=$5 AND deleted_at IS NULL`+fence, account, id, scan, position, body)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrSweepChanged
	}
	return nil
}
