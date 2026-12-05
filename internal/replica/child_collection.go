package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// childCollection describes how a child table stores the records that one
// parent lists. The child list route names the parent, so the parent key is not
// part of the payload.
type childCollection struct {
	// identify validates one record and returns its fields and Olist ID.
	identify func([]byte) (fields, int64, error)
	// identityReference names a required reference whose Olist ID is the child ID.
	identityReference *ResourceRelation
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
	// parentKey keys a child by its parent and its Olist ID, for a record whose
	// Olist ID is shared by several parents (the deposit balances of a product).
	parentKey bool
	// source says whether one collection is the whole set (see observationSource).
	source observationSource
	// retire bounds the rows that one collection can retire. A collection that
	// reads one window of a history must never retire a row outside it.
	retire *retireWindow
}

// retireWindow limits the tombstone of a complete collection to the window that
// the request really read. The bounds are inclusive: the request reaches past the
// window on each side, so a day on a window bound is fully inside the request and
// is not a partial answer. A day outside the window is never retired.
type retireWindow struct {
	column, from, to string
}

// spec returns the registered spec of a resource.
func (r Resource) spec() ResourceSpec {
	spec, _ := ResourceByName(r.Name)
	return spec
}

// storeChildPage replaces one page of the children of one parent. The parent's
// revision fences a collection that started before a newer parent observation.
// A complete collection counts the children that it did not return, and its
// source says when they are deleted.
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
	localID, ok, err := resolveChildParent(ctx, tx, spec, account, parentID, parentRevision, revision, collection.parentCheck)
	if err != nil || !ok {
		return err
	}
	// The page applied, so the parent row observes this collection now (D0079). A
	// page that a newer parent observation fenced above sets nothing.
	if err := r.markObservedCollection(ctx, tx, spec, account, parentID, revision); err != nil {
		return err
	}

	// A listed child keeps its record in list_item. Any other child has no list
	// or detail of its own, so raw is its only copy.
	payload, payloadColumns, payloadValues, payloadUpdate := "raw", "raw", "$4", "raw=excluded.raw"
	if collection.listed {
		payload, payloadColumns, payloadValues = "list_item", "list_item,list_revision", "$4,$5"
		payloadUpdate = "list_item=excluded.list_item,list_revision=excluded.list_revision,reference_item=NULL"
	}
	typed := r.typedProjection(collection.detail, "c", payload)
	pendingColumns, pendingValues, pendingUpdate := "", "", ""
	if collection.pending {
		pendingColumns, pendingValues = ",detail_pending", ",true"
		pendingUpdate = ",detail_pending=c.detail_pending OR c.list_item IS DISTINCT FROM excluded.list_item"
	}
	conflict := "(account_id,olist_id)"
	if collection.parentKey {
		conflict = "(account_id," + column + ",olist_id)"
	}
	referenceColumn, referenceValue, referenceUpdate := "", "", ""
	if collection.identityReference != nil {
		referenceColumn = "," + collection.identityReference.Column
		referenceValue = ",$6"
		referenceUpdate = "," + collection.identityReference.Column + "=excluded." + collection.identityReference.Column
	}
	statement := fmt.Sprintf(`INSERT INTO %s AS c
  (account_id,olist_id,%s,%s,revision,synced_at,missed_scans%s%s%s)
  SELECT $1,$2,$3,%s,$5,statement_timestamp(),0%s%s%s FROM (SELECT $4::jsonb r) s
  ON CONFLICT `+conflict+` DO UPDATE SET
   %s=excluded.%s,%s,revision=excluded.revision,synced_at=excluded.synced_at,
   deleted_at=NULL,missed_scans=0%s%s%s
  WHERE replica.observation_is_current(c.revision,excluded.revision,NULL,NULL)
  RETURNING id`,
		r.Table(), column, payloadColumns, pendingColumns, typed.columns, referenceColumn, payloadValues, pendingValues, typed.values, referenceValue,
		column, column, payloadUpdate, pendingUpdate, typed.assignments, referenceUpdate)
	// Validate the whole page before storing a row: a repeated identity is a
	// malformed answer, and half of it must not replace the collection.
	items := make([]fields, 0, len(page.Items))
	ids := make([]int64, 0, len(page.Items))
	seen := make(map[int64]bool, len(page.Items))
	for _, body := range page.Items {
		item, id, err := collection.identify(body)
		if err != nil {
			return err
		}
		if seen[id] {
			return telemetry.NewCause("duplicate child identity")
		}
		seen[id] = true
		items = append(items, item)
		ids = append(ids, id)
	}
	for i, body := range page.Items {
		var rowID int64
		args := []any{account, ids[i], localID, body, revision}
		if collection.identityReference != nil {
			reference, err := decoded.ReferenceOf(items[i]["id"])
			if err != nil || reference.ID() <= 0 {
				return telemetry.NewCause("invalid child reference identity")
			}
			target, err := StoreReference(ctx, tx, account, collection.identityReference.Target.Name, revision, reference, false)
			if err != nil {
				return err
			}
			args = append(args, target)
		}
		err = tx.QueryRow(ctx, statement, args...).Scan(&rowID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if collection.observe != nil {
			if err := collection.observe(ctx, tx, account, rowID, revision, items[i]); err != nil {
				return err
			}
		}
	}
	if !complete {
		return nil
	}
	if err := retireChildren(ctx, tx, r, column, "olist_id", account, localID, revision, ids, collection.source, collection.retire); err != nil {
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
// parent fence and the same deletion rule as storeChildPage. write upserts one
// row, keyed by (account_id, parent, ordinal), and reports whether it wrote one:
// a record that names no row of its own keeps no position, so the row that held
// that position retires.
func (r Resource) replaceChildLinks(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64,
	rows []json.RawMessage, source observationSource, write childLinkWriter) error {
	identities := make(map[int64]bool, len(rows))
	validateAndWrite := func(ctx context.Context, tx Tx, account string, parentID, ordinal, revision int64, body []byte) (bool, error) {
		// A record that supplies an identity cannot appear twice in the same
		// collection, and the identity is normalized first: 7 and "7" are the same.
		var row fields
		if json.Unmarshal(body, &row) != nil {
			return false, telemetry.NewCause("invalid child row")
		}
		identity, err := decoded.ReferenceOf(row["id"])
		if err != nil {
			return false, err
		}
		if identity.ID() > 0 {
			if identities[identity.ID()] {
				return false, telemetry.NewCause("repeated child identity")
			}
			identities[identity.ID()] = true
		}
		return write(ctx, tx, account, parentID, ordinal, revision, body)
	}
	return r.replaceOrdinalRows(ctx, tx, account, parentID, parentRevision, revision, rows, source, validateAndWrite)
}

func (r Resource) replaceOrdinalRows(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64,
	rows []json.RawMessage, source observationSource, write childLinkWriter) error {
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
	// The rows applied, so the parent row observes this collection now (D0079).
	if err := r.markObservedCollection(ctx, tx, spec, account, parentID, revision); err != nil {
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
	return retireChildren(ctx, tx, r, column, "ordinal", account, localID, revision, keys, source, nil)
}

// observationSource says how an owned child collection was observed. It selects
// the one deletion rule of a row that the collection omits. The rule follows the
// source, not the table:
//   - authoritativeObservation: the array of a parent detail, or of a child
//     route that answers without pages. It is the whole set, so an omitted row
//     is deleted at once. An absent or null field is no observation and never
//     reaches this rule.
//   - listObservation: an array that a list item embeds, or a list route that is
//     read page by page. The contract does not document an embedded array as the
//     whole set, and a record can move between two pages, so an omitted row needs
//     two complete observations without it.
//
// The zero value is listObservation, the rule that deletes later.
//
// Order items, contact people, contact type memberships and the cash statement
// children keep no miss count. Their own writers delete at once (contact types
// also from a list item).
type observationSource int

const (
	listObservation observationSource = iota
	authoritativeObservation
)

// detailSource is the source of an array that a parent response carries.
func detailSource(detail bool) observationSource {
	if detail {
		return authoritativeObservation
	}
	return listObservation
}

// misses is the number of earlier observations that must already miss a row
// before this one deletes it.
func (s observationSource) misses() int {
	if s == authoritativeObservation {
		return 0
	}
	return tombstoneAfterMisses
}

// tombstoneAfterMisses makes the second complete list observation without a
// child delete it.
const tombstoneAfterMisses = 1

// retireChildren counts one complete collection. A child below this revision
// that keys does not name is deleted when the rule of the source allows it. keys
// must not be nil: SQL compares nothing with a NULL array.
func retireChildren(ctx context.Context, tx Tx, child Resource, parentColumn, keyColumn, account string,
	parentID, revision int64, keys []int64, source observationSource, window *retireWindow) error {
	args := []any{account, parentID, revision, keys}
	// A date-time column is stored in UTC, so the window compares the local date
	// that the upstream filter uses.
	guard := ""
	if window != nil {
		local := "(" + window.column + " AT TIME ZONE 'America/Sao_Paulo')::date"
		guard = " AND " + local + " >= $5::date AND " + local + " <= $6::date"
		args = append(args, window.from, window.to)
	}
	deletes := "missed_scans>=" + strconv.Itoa(source.misses())
	_, err := tx.Exec(ctx, `UPDATE `+child.Table()+` SET missed_scans=missed_scans+1,
 deleted_at=CASE WHEN `+deletes+` THEN statement_timestamp() ELSE NULL END,
 revision=CASE WHEN `+deletes+` THEN $3 ELSE revision END
 WHERE account_id=$1 AND `+parentColumn+`=$2 AND deleted_at IS NULL AND revision<$3
 AND NOT (`+keyColumn+`=ANY($4::bigint[]))`+guard, args...)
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
	if spec.Parent == Products {
		// A service has no product row, so its product collections are not stored.
		if service, err := isService(ctx, tx, account, parentID); err != nil || service {
			return 0, false, err
		}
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

// ownedRows reads the rows of one owned collection. The second result says
// whether the response carries the collection: only an array does, and an absent
// field does only when the registry says it means no rows (D0079). A null value
// is no observation of the collection.
func ownedRows(value json.RawMessage, absentEmpty bool) ([]json.RawMessage, bool, error) {
	if len(value) == 0 {
		return nil, absentEmpty, nil
	}
	if string(bytes.TrimSpace(value)) == "null" {
		return nil, false, nil
	}
	var rows []json.RawMessage
	if json.Unmarshal(value, &rows) != nil || rows == nil {
		return nil, false, telemetry.NewCause("expected an array in a child field")
	}
	return rows, true, nil
}

// childItems returns the rows of a nested owned collection, so a caller that
// reached the field through another object keeps one decoder.
func childItems(item fields, path string) ([]json.RawMessage, bool, error) {
	return ownedRows(item[path], false)
}

// markObservedCollection marks the declared owned collection of a child, when the
// parent declares one, with the revision of the response that carried it. A child
// whose parent declares no collection sets nothing.
func (r Resource) markObservedCollection(ctx context.Context, tx Tx, spec ResourceSpec, account string, parentID, revision int64) error {
	parent, ok := ResourceByName(spec.Parent.Name)
	if !ok {
		return nil
	}
	collection, ok := parent.Collection(r)
	if !ok {
		return nil
	}
	return markCollectionObserved(ctx, tx, spec.Parent, account, parentID, collection, revision)
}

// markCollectionObserved stores the observation of one owned collection: the
// revision of the response that carried its array (D0079).
func markCollectionObserved(ctx context.Context, tx Tx, parent Resource, account string, parentID int64,
	collection Collection, revision int64) error {
	if collection.Column == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE `+parent.Table()+` SET `+
		collection.ObservationColumn("checked_at")+`=statement_timestamp(),`+
		collection.ObservationColumn("revision")+`=$3 WHERE account_id=$1 AND olist_id=$2`,
		account, parentID, revision)
	return err
}

// storeCollection stores one owned collection of a parent row from a field of
// its response. Only an array sets the collection observation and replaces the
// rows; a null value does neither (D0079).
func (r Resource) storeCollection(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64,
	item fields, field string, child Resource, source observationSource, write childLinkWriter) error {
	spec, ok := ResourceByName(r.Name)
	if !ok {
		return telemetry.NewCause("unknown parent resource")
	}
	collection, ok := spec.Collection(child)
	if !ok {
		return telemetry.NewCause("undeclared owned collection")
	}
	rows, observed, err := ownedRows(item[field], collection.AbsentEmpty)
	if err != nil || !observed {
		return err
	}
	if collection.IDIsData {
		return child.replaceOrdinalRows(ctx, tx, account, parentID, parentRevision, revision, rows, source, write)
	}
	return child.replaceChildLinks(ctx, tx, account, parentID, parentRevision, revision, rows, source, write)
}

// snapshotRow upserts one row of a snapshot collection. The position is the only
// identity of the row, so every typed column takes the new value, also when the
// record omits it: the stored value can belong to another record.
func snapshotRow(child Resource) childLinkWriter {
	write := snapshotValueRow(child)
	return func(ctx context.Context, tx Tx, account string, parentID, ordinal, revision int64, body []byte) (bool, error) {
		if _, err := decodeObject(body, telemetry.NewCause("invalid child collection entry")); err != nil {
			return false, err
		}
		return write(ctx, tx, account, parentID, ordinal, revision, body)
	}
}

func snapshotValueRow(child Resource) childLinkWriter {
	return func(ctx context.Context, tx Tx, account string, parentID, ordinal, revision int64, body []byte) (bool, error) {
		spec := child.spec()
		column, ok := spec.ParentColumn()
		if !ok {
			return false, telemetry.NewCause("child resource has no registered parent relation")
		}
		typed := projectInsert(spec.typedFields)
		_, err := tx.Exec(ctx, `INSERT INTO `+child.Table()+` AS c
 (account_id,`+column+`,ordinal,raw,revision,synced_at,missed_scans`+typed.columns+`)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0`+typed.values+` FROM (SELECT $4::jsonb r) item
 ON CONFLICT (account_id,`+column+`,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0`+snapshotAssignments(spec.typedFields, "c")+`
 WHERE replica.observation_is_current(c.revision,excluded.revision,NULL,NULL)`,
			account, parentID, ordinal, json.RawMessage(body), revision)
		return true, err
	}
}

// snapshotAssignments sets every typed column of a snapshot row on conflict. A
// field with an anchor keeps the value of a live row when the new record omits
// it and the anchor column does not change.
func snapshotAssignments(typed []typedField, alias string) string {
	var assignments strings.Builder
	for _, field := range typed {
		if field.generated || field.customEnum {
			continue
		}
		value := "excluded." + field.column
		if field.anchor != "" {
			value = "CASE WHEN excluded.raw#>'{" + field.detailPath + "}' IS NOT NULL THEN " + value +
				" WHEN " + alias + ".deleted_at IS NULL AND " + alias + "." + field.anchor + " IS NOT DISTINCT FROM excluded." +
				field.anchor + " THEN " + alias + "." + field.column + " END"
		}
		assignments.WriteString("," + field.column + "=" + value)
	}
	return assignments.String()
}
