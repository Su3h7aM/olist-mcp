package replica

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// ErrSweepChanged means a sweep lost its cursor or could not prove completeness.
var ErrSweepChanged = telemetry.NewCause("list changed during sweep")

// currentRow returns the local key of the row that one observation wrote, or
// zero when a newer observation replaced it.
func currentRow(ctx context.Context, tx Tx, r Resource, account string, id, revision int64) (int64, error) {
	var localID int64
	err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT id FROM `+r.Table()+`
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND deleted_at IS NULL),0)`, account, id, revision).Scan(&localID)
	return localID, err
}

// StartSweep records an active cursor. A complete read-through page can
// publish when there is no active cursor and its observation is newer.
func (r Resource) StartSweep(ctx context.Context, tx Tx, account string, revision int64, replace bool) (bool, error) {
	if err := lockResource(ctx, tx, account); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO `+r.ScanTable()+` AS s (account_id,revision)
 SELECT $1,$2 WHERE NOT EXISTS (SELECT FROM replica_coverage WHERE account_id=$1 AND resource=$4 AND list_revision >= $2)
 ON CONFLICT (account_id) DO UPDATE SET revision=excluded.revision WHERE $3 AND s.revision < excluded.revision`, account, revision, replace, r.Name)
	return tag.RowsAffected() == 1, err
}

// CheckSweep prevents a superseded lease from writing a page into the active
// sweep. The account lock protects the cursor until the store commits.
func (r Resource) CheckSweep(ctx context.Context, tx Tx, account string, revision int64) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM `+r.ScanTable()+` WHERE account_id=$1 AND revision=$2)`,
		account, revision).Scan(&active); err != nil {
		return err
	}
	if !active {
		return ErrSweepChanged
	}
	return nil
}

// CompleteSweep publishes a single read-through page after checking its count.
func (r Resource) CompleteSweep(ctx context.Context, tx Tx, account string, revision, total int64) error {
	_, err := r.completeSweep(ctx, tx, account, revision, &total, false, nil, nil)
	return err
}

// NextSweepMiss returns the second miss with the lowest ID above after. A second
// miss requires a detail check. The IDs of lastPage are excluded: the caller can
// ask before it stores the last page.
func (r Resource) NextSweepMiss(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string, revision, after int64, lastPage []int64) (int64, bool, error) {
	var id int64
	err := db.QueryRow(ctx, `SELECT olist_id FROM `+r.Table()+` p WHERE `+sweepMiss+`
 AND missed_scans>=1 AND olist_id>$4 AND olist_id <> ALL(COALESCE($5::bigint[],'{}')) ORDER BY olist_id LIMIT 1`, account, revision, r.Name, after, lastPage).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// A positive observation or gateway write after the sweep began can still
// cover a row that moved out of the sweep's offset range.
const sweepMiss = `p.account_id=$1 AND p.scan_revision IS DISTINCT FROM $2 AND p.deleted_at IS NULL
 AND p.revision < $2 AND COALESCE(p.list_revision,0) < $2
 AND NOT EXISTS (SELECT FROM replica_coverage c WHERE c.account_id=$1 AND c.resource=$3
  AND (c.pending_list_writes->>p.olist_id::text)::bigint >= $2)`

// PublishSweep publishes distinct records and reconciles misses. A second
// miss needs a negative detail observation when the resource has a detail route.
func (r Resource) PublishSweep(ctx context.Context, tx Tx, account string, revision int64, missing, retained []int64) (int64, error) {
	return r.completeSweep(ctx, tx, account, revision, nil, true, missing, retained)
}

func (r Resource) completeSweep(ctx context.Context, tx Tx, account string, revision int64, total *int64, reconcile bool, missing, retained []int64) (int64, error) {
	if err := r.finishSweep(ctx, tx, account, revision); err != nil {
		return 0, err
	}
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+r.Table()+`
 WHERE account_id=$1 AND scan_revision=$2 AND deleted_at IS NULL`, account, revision).Scan(&count); err != nil {
		return 0, err
	}
	if total != nil && count != *total {
		return 0, ErrSweepChanged
	}
	if reconcile {
		clearPending := ""
		if r.HasDetailStage() {
			clearPending = ",detail_pending=false"
		}
		// A tombstone also ends observations of owned collections. A restored
		// row reads them again (D0079).
		clearPending += r.spec().ClearCollectionsSQL()
		if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` p SET missed_scans=LEAST(missed_scans+1,2),
   deleted_at=CASE WHEN missed_scans>=1 THEN statement_timestamp() ELSE NULL END,
   revision=CASE WHEN missed_scans>=1 THEN $2 ELSE revision END`+clearPending+`
   WHERE `+sweepMiss+` AND (missed_scans=0 OR $4 OR olist_id=ANY($5))`,
			account, revision, r.Name, r.spec().Detail.Operation == "", missing); err != nil {
			return 0, err
		}
	}
	if err := r.publishListItems(ctx, tx, account, revision, retained); err != nil {
		return 0, err
	}
	return count, r.publishRevision(ctx, tx, account, revision)
}

// PublishParentWalk publishes coverage for a list that names a parent. Each
// parent has its own collection reconciliation.
func (r Resource) PublishParentWalk(ctx context.Context, tx Tx, account string, revision int64) error {
	if err := r.finishSweep(ctx, tx, account, revision); err != nil {
		return err
	}
	return r.publishRevision(ctx, tx, account, revision)
}

func (r Resource) finishSweep(ctx context.Context, tx Tx, account string, revision int64) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM `+r.ScanTable()+` WHERE account_id=$1 AND revision=$2`, account, revision)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrSweepChanged
	}
	return nil
}

func (r Resource) publishRevision(ctx context.Context, tx Tx, account string, revision int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO replica_coverage AS c (account_id,resource,list_revision,list_order)
 VALUES ($1,$2,$3,replica.list_observation_order($1,$2))
 ON CONFLICT (account_id,resource) DO UPDATE SET list_revision=excluded.list_revision,list_order=excluded.list_order,
 pending_list_writes=c.pending_list_writes - ARRAY(
  SELECT pending.key FROM jsonb_each_text(c.pending_list_writes) pending
  WHERE EXISTS (SELECT FROM `+PublishedListTable+` l WHERE l.account_id=$1 AND l.table_name=$2
   AND l.olist_id=pending.key::bigint AND l.list_revision>=pending.value::bigint)
   OR EXISTS (SELECT FROM `+r.Table()+` p WHERE p.account_id=$1 AND p.olist_id=pending.key::bigint
    AND p.deleted_at IS NOT NULL AND p.revision>=pending.value::bigint))`, account, r.Name, revision)
	return err
}

func (r Resource) Table() string { return pgx.Identifier{"replica", r.Name}.Sanitize() }

func (r Resource) ScanTable() string {
	return pgx.Identifier{"replica", r.Name + "_scan"}.Sanitize()
}

// Keep the first position seen in this sweep. Offset drift and partition
// changes can return the same ID on more than one page.
func (r Resource) setPosition(ctx context.Context, tx Tx, account string, id, scan, position int64) error {
	_, err := tx.Exec(ctx, `UPDATE `+r.Table()+` p SET scan_revision=$3, list_position=$4, missed_scans=0
 WHERE account_id=$1 AND olist_id=$2 AND COALESCE(scan_revision,0) < $3
 AND list_item IS NOT NULL AND deleted_at IS NULL
 AND NOT EXISTS (SELECT FROM replica_coverage c WHERE c.account_id=$1 AND c.resource=$5
  AND (c.pending_list_writes->>p.olist_id::text)::bigint > COALESCE(p.list_revision,0))`, account, id, scan, position, r.Name)
	return err
}
