package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// childCollection describes how a child table stores the records that one
// parent lists. The child list route names the parent, so the parent key is not
// part of the payload.
type childCollection struct {
	// identify validates one record and returns its fields and Olist ID.
	identify func([]byte) (fields, int64, error)
	// observe stores what the typed projection cannot: relations, enum slugs and
	// timestamps that the payload writes in another format. It runs after the row
	// upsert, so a record that a newer observation won is not overwritten.
	observe func(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error
	// detail marks a collection whose records are the detail form of the child.
	detail bool
	// listed marks a synced child: every row keeps the list item and the
	// revision of the collection that observed it.
	listed bool
	// pending marks a resource with a detail stage: a new or changed collection
	// puts the row back in the detail queue.
	pending bool
	// parentCheck names the parent columns that prove a complete collection of a
	// resource whose extent is not listed on its own: <parentCheck>_checked_at
	// and <parentCheck>_revision. An empty collection then still has a proof, and
	// a collection older than the stored revision is refused. The receipts use
	// "receipts".
	parentCheck string
}

// storeChildPage replaces one page of the children of one parent. The parent's
// revision fences a collection that started before a newer parent observation.
// A complete collection tombstones the children that it did not return, and a
// child is deleted after two complete collections without it.
func (r Resource) storeChildPage(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64,
	page ListPage, complete bool, collection childCollection) error {
	spec, ok := ResourceByName(r.Name)
	if !ok || spec.Parent.Name == "" {
		return telemetry.NewCause("child resource has no registered parent")
	}
	column, ok := spec.ParentColumn()
	if !ok {
		return telemetry.NewCause("child resource has no registered parent relation")
	}
	if collection.pending && !collection.listed {
		// The pending flag compares the list item of two collections.
		return telemetry.NewCause("child collection tracks a detail without its list item")
	}
	// Validate every identity before the first write. A duplicate must not
	// partially replace rows or reconcile the collection.
	seen := make(map[int64]bool, len(page.Items))
	for _, body := range page.Items {
		_, id, err := collection.identify(body)
		if err != nil {
			return err
		}
		if seen[id] {
			return telemetry.NewCause("duplicate child identity")
		}
		seen[id] = true
	}
	localID, ok, err := resolveChildParent(ctx, tx, spec, account, parentID, parentRevision, revision, collection.parentCheck)
	if err != nil || !ok {
		return err
	}

	typed := r.typedProjection(collection.detail, "c", "raw")
	listedColumns, listedValues, listedUpdate := "", "", ""
	if collection.listed {
		listedColumns, listedValues = ",list_item,list_revision", ",$4,$5"
		listedUpdate = ",list_item=excluded.list_item,list_revision=excluded.list_revision"
	}
	pendingColumns, pendingValues, pendingUpdate := "", "", ""
	if collection.pending {
		pendingColumns, pendingValues = ",detail_pending", ",true"
		pendingUpdate = ",detail_pending=c.detail_pending OR c.list_item IS DISTINCT FROM excluded.list_item"
	}
	statement := fmt.Sprintf(`INSERT INTO %s AS c
  (account_id,olist_id,%s,raw,revision,synced_at,missed_scans%s%s%s)
  SELECT $1,$2,$3,$4,$5,statement_timestamp(),0%s%s%s FROM (SELECT $4::jsonb r) s
  ON CONFLICT (account_id,olist_id) DO UPDATE SET
   %s=excluded.%s,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,
   deleted_at=NULL,missed_scans=0%s%s%s
  WHERE replica.observation_is_current(c.revision,excluded.revision,NULL,NULL)
  RETURNING id`,
		r.Table(), column, listedColumns, pendingColumns, typed.columns, listedValues, pendingValues, typed.values,
		column, column, listedUpdate, pendingUpdate, typed.assignments)
	ids := make([]int64, 0, len(page.Items))
	for _, body := range page.Items {
		item, id, err := collection.identify(body)
		if err != nil {
			return err
		}
		ids = append(ids, id)
		var rowID int64
		err = tx.QueryRow(ctx, statement, account, id, localID, body, revision).Scan(&rowID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if collection.observe != nil {
			if err := collection.observe(ctx, tx, account, rowID, revision, item); err != nil {
				return err
			}
		}
	}
	if !complete {
		return nil
	}
	if err := retireChildren(ctx, tx, r, column, "olist_id", account, localID, revision, ids); err != nil {
		return err
	}
	if collection.parentCheck == "" {
		return nil
	}
	_, err = tx.Exec(ctx, `UPDATE `+spec.Parent.Table()+` SET `+collection.parentCheck+`_checked_at=statement_timestamp(),
  `+collection.parentCheck+`_revision=$2 WHERE id=$1`, localID, revision)
	return err
}

// replaceChildLinks replaces the rows of one child collection whose records have
// no Olist identity: the position in the parent is the key. It applies the same
// parent fence and the same two-collection tombstone as storeChildPage. write
// upserts one row, keyed by (account_id, parent, ordinal), and reports whether it
// wrote one: a record that names no row of its own keeps no position, so the row
// that held that position can retire.
func (r Resource) replaceChildLinks(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64,
	rows []json.RawMessage, write childLinkWriter) error {
	spec, ok := ResourceByName(r.Name)
	if !ok || spec.Parent.Name == "" {
		return telemetry.NewCause("child resource has no registered parent")
	}
	column, ok := spec.ParentColumn()
	if !ok {
		return telemetry.NewCause("child resource has no registered parent relation")
	}
	localID, keep, err := resolveChildParent(ctx, tx, spec, account, parentID, parentRevision, revision, "")
	if err != nil || !keep {
		return err
	}
	keys := make([]int64, 0, len(rows))
	for ordinal, body := range rows {
		written, err := write(ctx, tx, account, localID, int64(ordinal), revision, body)
		if err != nil {
			return err
		}
		if written {
			keys = append(keys, int64(ordinal))
		}
	}
	return retireChildren(ctx, tx, r, column, "ordinal", account, localID, revision, keys)
}

// retireChildren counts one complete collection. A child that two complete
// collections in a row do not carry is deleted.
func retireChildren(ctx context.Context, tx Tx, child Resource, parentColumn, keyColumn, account string, parentID, revision int64, keys []int64) error {
	_, err := tx.Exec(ctx, `UPDATE `+child.Table()+` SET missed_scans=missed_scans+1,
 deleted_at=CASE WHEN missed_scans>=1 THEN statement_timestamp() ELSE NULL END,
 revision=CASE WHEN missed_scans>=1 THEN $3 ELSE revision END
 WHERE account_id=$1 AND `+parentColumn+`=$2 AND deleted_at IS NULL AND revision<$3
 AND NOT (`+keyColumn+`=ANY($4::bigint[]))`, account, parentID, revision, keys)
	return err
}

// resolveChildParent returns the local key of the parent row that a collection
// describes. A false result means a newer observation owns the parent, so the
// collection is skipped.
func resolveChildParent(ctx context.Context, tx Tx, spec ResourceSpec, account string, parentID, parentRevision, revision int64,
	parentCheck string) (int64, bool, error) {
	if err := lockResource(ctx, tx, account); err != nil {
		return 0, false, err
	}
	var localID, currentRevision, checkedRevision int64
	checkColumn := "0::bigint"
	if parentCheck != "" {
		checkColumn = "COALESCE(" + parentCheck + "_revision,0)"
	}
	err := tx.QueryRow(ctx, `SELECT id,revision,`+checkColumn+` FROM `+spec.Parent.Table()+`
  WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL`, account, parentID).Scan(&localID, &currentRevision, &checkedRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, telemetry.NewCause("child parent is not replicated")
	}
	if err != nil {
		return 0, false, err
	}
	fence := parentRevision
	if fence == 0 {
		fence = revision - 1
	}
	if currentRevision > fence || checkedRevision >= revision {
		return 0, false, nil
	}
	return localID, true, nil
}
