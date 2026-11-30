package replica

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// ErrSweepChanged means that the upstream list changed during pagination.
var ErrSweepChanged = telemetry.NewCause("list changed during sweep")

// currentRow returns the local key of the row that one observation wrote, or
// zero when a newer observation replaced it.
func currentRow(ctx context.Context, tx Tx, r Resource, account string, id, revision int64) (int64, error) {
	var localID int64
	err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT id FROM `+r.Table()+`
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND deleted_at IS NULL),0)`, account, id, revision).Scan(&localID)
	return localID, err
}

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
	_, err := r.completeSweep(ctx, tx, account, revision, &total, reconcile)
	return err
}

// CompletePartitionedSweep publishes the union of all partitions. The same
// row can contribute to several upstream totals.
func (r Resource) CompletePartitionedSweep(ctx context.Context, tx Tx, account string, revision int64) (int64, error) {
	return r.completeSweep(ctx, tx, account, revision, nil, true)
}

func (r Resource) completeSweep(ctx context.Context, tx Tx, account string, revision int64, total *int64, reconcile bool) (int64, error) {
	if err := lockResource(ctx, tx, account); err != nil {
		return 0, err
	}
	var observed, count int64
	if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE deleted_at IS NULL)
 FROM `+r.Table()+` WHERE account_id=$1 AND scan_revision=$2`, account, revision).Scan(&observed, &count); err != nil {
		return 0, err
	}
	if total != nil {
		observed = *total
	}
	if count != observed {
		return 0, ErrSweepChanged
	}
	if reconcile {
		var misplaced bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM `+r.Table()+`
 WHERE account_id=$1 AND scan_revision IS DISTINCT FROM $2 AND deleted_at IS NULL AND list_revision>$2)`, account, revision).Scan(&misplaced); err != nil {
			return 0, err
		}
		if misplaced {
			return 0, ErrSweepChanged
		}
		clearPending := ""
		if r.HasDetailStage() {
			clearPending = ",detail_pending=false"
		}
		// A row that this sweep tombstones also ends the observation of its owned
		// collections, so a restored row reads them again (D0079).
		clearPending += r.spec().ClearCollectionsSQL()
		if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` SET missed_scans=LEAST(missed_scans+1,2),
   deleted_at=CASE WHEN missed_scans>=1 THEN statement_timestamp() ELSE NULL END,
   revision=CASE WHEN missed_scans>=1 THEN $2 ELSE revision END`+clearPending+`
   WHERE account_id=$1 AND scan_revision IS DISTINCT FROM $2 AND deleted_at IS NULL
   AND revision < $2 AND COALESCE(list_revision,0) < $2`, account, revision); err != nil {
			return 0, err
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE `+r.ScanTable()+` SET ready=true WHERE account_id=$1 AND revision=$2`, account, revision)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() != 1 {
		return 0, ErrSweepChanged
	}
	// Publication can exclude a row without changing the row itself. Count that
	// change before replacing the revision used to admit it.
	_, err = tx.Exec(ctx, `SELECT replica.count_table_change($1,$2)
 WHERE EXISTS (SELECT FROM replica_coverage c
 WHERE c.account_id=$1 AND c.resource=$2 AND c.list_revision IS NOT NULL AND c.list_revision<>$3
 AND EXISTS (SELECT FROM `+r.Table()+` p
  WHERE p.account_id=$1 AND p.deleted_at IS NULL AND p.missed_scans=0
  AND COALESCE(replica.list_membership(p.scan_revision,p.list_revision,c.list_revision),false)
      IS DISTINCT FROM COALESCE(replica.list_membership(p.scan_revision,p.list_revision,$3),false))
 )`, account, r.Name, revision)
	if err != nil {
		return 0, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_revision) VALUES ($1,$2,$3)
 ON CONFLICT (account_id,resource) DO UPDATE SET list_revision=excluded.list_revision`, account, r.Name, revision)
	if err == nil && len(windowMappings[r]) > 0 {
		// The whole sweep covers writes whose identities could not be recovered.
		_, err = tx.Exec(ctx, `DELETE FROM replica_window_write_fences WHERE account_id=$1 AND resource=$2 AND revision<$3`, account, r.Name, revision)
	}
	return count, err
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

// A repeat can take a new position only after the sweep enters a new partition.
func (r Resource) setPosition(ctx context.Context, tx Tx, account string, id, scan, position, partitionStart int64, body []byte, fence string) error {
	tag, err := tx.Exec(ctx, `UPDATE `+r.Table()+` SET scan_revision=$3, list_position=$4, missed_scans=0
 WHERE account_id=$1 AND olist_id=$2
 AND (scan_revision IS DISTINCT FROM $3 OR list_position < $6)
 AND list_item=$5 AND deleted_at IS NULL`+fence, account, id, scan, position, body, partitionStart)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrSweepChanged
	}
	return nil
}
