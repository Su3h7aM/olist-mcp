package replica

import (
	"context"
	"errors"
	"slices"
	"strings"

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

// StartReadSweep records a cursor for a complete read-through page of one route,
// unless a sweep runs or a newer observation published the route.
func (r Resource) StartReadSweep(ctx context.Context, tx Tx, account string, revision int64, route ListRoute) (bool, error) {
	if err := lockResource(ctx, tx, account); err != nil {
		return false, err
	}
	var newer bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica_list_routes
 WHERE account_id=$1 AND resource=$2 AND route=$3 AND list_revision >= $4)`, account, r.Name, route.name, revision).Scan(&newer); err != nil || newer {
		return false, err
	}
	return r.StartSweep(ctx, tx, account, revision, false)
}

// CompleteSweep publishes a single read-through page of the primary list after
// checking its count.
func (r Resource) CompleteSweep(ctx context.Context, tx Tx, account string, revision, total int64) error {
	return r.CompleteRouteSweep(ctx, tx, account, revision, total, PrimaryRoute)
}

// CompleteRouteSweep is CompleteSweep for a page of one list route.
func (r Resource) CompleteRouteSweep(ctx context.Context, tx Tx, account string, revision, total int64, route ListRoute) error {
	_, err := r.completeSweep(ctx, tx, account, revision, sweepPublication{routes: []ListRoute{route}, total: &total})
	return err
}

// NextSweepMiss returns the second miss with the lowest ID above after. A second
// miss requires a detail check. The IDs of lastPage are excluded: the caller can
// ask before it stores the last page.
func (r Resource) NextSweepMiss(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string, revision, after int64, lastPage []int64) (int64, bool, error) {
	var id int64
	err := db.QueryRow(ctx, `SELECT olist_id FROM `+r.Table()+` p WHERE `+r.sweepMiss()+`
 AND missed_scans>=1 AND olist_id>$4 AND olist_id <> ALL(COALESCE($5::bigint[],'{}')) ORDER BY olist_id LIMIT 1`, account, revision, r.Name, after, lastPage).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// sweepMiss matches the rows that no route of the sweep $2 listed. A positive
// observation or gateway write after the sweep began can still cover a row that
// moved out of the sweep's offset range. Payment form 1 is a constant of the
// contract that no list returns.
func (r Resource) sweepMiss() string {
	condition := `p.account_id=$1 AND p.deleted_at IS NULL AND p.revision < $2`
	for _, route := range r.table().ListRoutes() {
		condition += ` AND p.` + route.scan + ` IS DISTINCT FROM $2 AND COALESCE(p.` + route.revision + `,0) < $2`
	}
	return condition + `
 AND NOT ($3 = 'payment_forms' AND p.olist_id = 1)
 AND NOT EXISTS (SELECT FROM replica_coverage c WHERE c.account_id=$1 AND c.resource=$3
  AND (c.pending_list_writes->>p.olist_id::text)::bigint >= $2)`
}

// sweepPublication says what the end of a sweep publishes.
type sweepPublication struct {
	// routes were read completely. withdrawn routes could not be read.
	routes, withdrawn []ListRoute
	// total is the count that a single read-through page reported.
	total *int64
	// reconcile counts the misses of a full sweep.
	reconcile         bool
	missing, retained []int64
}

// PublishSweep publishes distinct records and reconciles misses. A second
// miss needs a negative detail observation when the resource has a detail route.
// A refused route is not published.
func (r Resource) PublishSweep(ctx context.Context, tx Tx, account string, revision int64, missing, retained []int64, refused ...ListRoute) (int64, error) {
	publication := sweepPublication{withdrawn: refused, reconcile: true, missing: missing, retained: retained}
	for _, route := range r.table().ListRoutes() {
		if !slices.Contains(refused, route) {
			publication.routes = append(publication.routes, route)
		}
	}
	return r.completeSweep(ctx, tx, account, revision, publication)
}

func (r Resource) completeSweep(ctx context.Context, tx Tx, account string, revision int64, publication sweepPublication) (int64, error) {
	if err := r.finishSweep(ctx, tx, account, revision); err != nil {
		return 0, err
	}
	seen := make([]string, len(publication.routes))
	for i, route := range publication.routes {
		seen[i] = route.scan + "=$2"
	}
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+r.Table()+`
 WHERE account_id=$1 AND (`+strings.Join(seen, " OR ")+`) AND deleted_at IS NULL`, account, revision).Scan(&count); err != nil {
		return 0, err
	}
	if publication.total != nil && count != *publication.total {
		return 0, ErrSweepChanged
	}
	if publication.reconcile {
		clearPending := ""
		if r.HasDetailStage() {
			clearPending = ",detail_pending=false"
		}
		// A tombstone also ends observations of owned collections. A restored
		// row reads them again (D0079).
		clearPending += r.table().ClearCollectionsSQL()
		if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` p SET missed_scans=LEAST(missed_scans+1,2),
   deleted_at=CASE WHEN missed_scans>=1 THEN statement_timestamp() ELSE NULL END,
   revision=CASE WHEN missed_scans>=1 THEN $2 ELSE revision END`+clearPending+`
   WHERE `+r.sweepMiss()+` AND (missed_scans=0 OR $4 OR olist_id=ANY($5))`,
			account, revision, r.Name, r.table().Detail.Operation == "", publication.missing); err != nil {
			return 0, err
		}
	}
	for _, route := range publication.withdrawn {
		if err := r.withdrawRoute(ctx, tx, account, route, revision); err != nil {
			return 0, err
		}
	}
	for _, route := range publication.routes {
		if err := r.publishListItems(ctx, tx, account, route, revision, publication.retained); err != nil {
			return 0, err
		}
		if r.HasAlternateList() {
			if err := r.publishRoute(ctx, tx, account, route, revision); err != nil {
				return 0, err
			}
		}
	}
	// A read-through of the alternate route observes no list of the resource.
	if !publication.reconcile && !slices.Contains(publication.routes, PrimaryRoute) {
		return count, nil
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

// setPosition places a row in the sweep of the primary list.
func (r Resource) setPosition(ctx context.Context, tx Tx, account string, id, scan, position int64) error {
	return r.setRoutePosition(ctx, tx, account, PrimaryRoute, id, scan, position)
}

// Keep the first position seen in this sweep. Offset drift and partition
// changes can return the same ID on more than one page.
func (r Resource) setRoutePosition(ctx context.Context, tx Tx, account string, route ListRoute, id, scan, position int64) error {
	_, err := tx.Exec(ctx, `UPDATE `+r.Table()+` p SET `+route.scan+`=$3, `+route.position+`=$4, missed_scans=0
 WHERE account_id=$1 AND olist_id=$2 AND COALESCE(`+route.scan+`,0) < $3
 AND `+route.item+` IS NOT NULL AND deleted_at IS NULL
 AND NOT EXISTS (SELECT FROM replica_coverage c WHERE c.account_id=$1 AND c.resource=$5
  AND (c.pending_list_writes->>p.olist_id::text)::bigint > COALESCE(p.`+route.revision+`,0))`, account, id, scan, position, r.Name)
	return err
}
