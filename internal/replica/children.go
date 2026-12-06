package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// rowOpt tunes the writer and the deletion rule of positional rows.
type rowOpt int

const (
	positional rowOpt = 1 << iota
	// snapshotRows take every typed value of the new record, because the position
	// is their only identity. Another row keeps what the record omits.
	snapshotRows
	// unscopedKey keys the conflict by (parent, ordinal), for a table whose unique
	// index leaves the account out.
	unscopedKey
	// scalarRows lets a row be a bare value, such as a form code.
	scalarRows
	// noMisses deletes an omitted row at once, because the table counts no misses.
	noMisses
	// hardDelete removes an omitted row, because the table keeps no tombstone.
	hardDelete
)

// childLinkWriter upserts one row of a child collection without an Olist
// identity, keyed by (account_id, parent, ordinal). It reports whether it wrote
// the row of that position.
type childLinkWriter func(context.Context, Tx, string, int64, int64, int64, []byte) (bool, error)

// links are the references that a positional row carries.
func (t *Table) links() []ResourceRelation {
	return slices.DeleteFunc(slices.Clone(t.Relations), func(r ResourceRelation) bool { return r.detail == "" && r.read == nil })
}

// positionSQL upserts one positional row. A reference key that the record omits
// keeps the stored value and a present 0 or null clears it.
func (t *Table) positionSQL() string {
	parent, _ := t.ParentColumn()
	columns, values, assignments := "", "", ""
	next := 6
	for _, link := range t.links() {
		names := []string{link.Column}
		if link.catalogue {
			names = catalogueColumns
		}
		present := strconv.Itoa(next + len(names))
		for _, name := range names {
			columns += "," + name
			values += ",$" + strconv.Itoa(next)
			assignments += "," + name + "=CASE WHEN $" + present + " THEN excluded." + name + " ELSE c." + name + " END"
			next++
		}
		next++
	}
	conflict := "(account_id," + parent + ",ordinal)"
	if t.rows&unscopedKey != 0 {
		conflict = "(" + parent + ",ordinal)"
	}
	typed := projectFields(t.typedFields, true, "c", "raw")
	if t.rows&snapshotRows != 0 {
		typed = projectInsert(t.typedFields)
		typed.assignments = snapshotAssignments(t.typedFields, "c")
	}
	revived, missed, zero := ",deleted_at=NULL", ",missed_scans", ",0"
	if t.rows&(noMisses|hardDelete) != 0 {
		missed, zero = "", ""
	}
	reset := revived
	if missed != "" {
		reset += ",missed_scans=0"
	}
	if t.rows&hardDelete != 0 {
		reset = ""
	}
	return `INSERT INTO ` + t.Table() + ` AS c
 (account_id,` + parent + `,ordinal,raw,revision,synced_at` + missed + columns + typed.columns + `)
 SELECT $1,$2,$3,r,$5,statement_timestamp()` + zero + values + typed.values + ` FROM (SELECT $4::jsonb r) item
 ON CONFLICT ` + conflict + ` DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at` + reset + assignments + typed.assignments + `
 WHERE replica.observation_is_current(c.revision,excluded.revision,NULL,NULL)`
}

// writeRow is the writer that the declarations of a positional table imply.
func (t *Table) writeRow(ctx context.Context, tx Tx, account string, parentID, ordinal, revision int64, body []byte) (bool, error) {
	if err := t.registered(); err != nil {
		return false, err
	}
	var entry fields
	if t.rows&scalarRows == 0 {
		var err error
		if entry, err = decodeObject(body, t.invalidRow()); err != nil {
			return false, err
		}
	}
	args := []any{account, parentID, ordinal, json.RawMessage(body), revision}
	for _, link := range t.links() {
		value, err := link.value(entry, true)
		if err != nil {
			return false, err
		}
		if link.catalogue {
			found, err := storeCatalogueReference(ctx, tx, account, revision, value, itemType(value.Body()))
			if err != nil {
				return false, err
			}
			args = append(args, found.product, found.service, value.Present())
			continue
		}
		key, err := reference{link, value}.store(ctx, tx, account, revision)
		if err != nil {
			return false, err
		}
		args = append(args, key, value.Present())
	}
	_, err := tx.Exec(ctx, t.compiled("position", t.positionSQL), args...)
	return true, err
}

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
	// noMisses marks a table that counts no misses: an omitted row is deleted.
	noMisses bool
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
type retireWindow struct{ column, from, to string }

func (t *Table) childSQL(column string, c childCollection) string {
	// A listed child keeps its record in list_item. Any other child has no list
	// or detail of its own, so raw is its only copy.
	payload, payloadColumns, payloadValues, payloadUpdate := "raw", "raw", "$4", "raw=excluded.raw"
	if c.listed {
		payload, payloadColumns, payloadValues = "list_item", "list_item,list_revision", "$4,$5"
		payloadUpdate = "list_item=excluded.list_item,list_revision=excluded.list_revision,reference_item=NULL"
	}
	typed := projectFields(t.typedFields, c.detail, "c", payload)
	extraColumns, extraValues, extraUpdate := ",missed_scans", ",0", ",missed_scans=0"
	if c.noMisses {
		extraColumns, extraValues, extraUpdate = "", "", ""
	}
	if c.pending {
		extraColumns, extraValues = extraColumns+",detail_pending", extraValues+",true"
		extraUpdate += ",detail_pending=c.detail_pending OR c.list_item IS DISTINCT FROM excluded.list_item"
	}
	conflict := "(account_id,olist_id)"
	if c.parentKey {
		conflict = "(account_id," + column + ",olist_id)"
	}
	if r := c.identityReference; r != nil {
		typed.columns, typed.values = typed.columns+","+r.Column, typed.values+",$6"
		typed.assignments += "," + r.Column + "=excluded." + r.Column
	}
	return fmt.Sprintf(`INSERT INTO %s AS c
  (account_id,olist_id,%s,%s,revision,synced_at%s%s)
  SELECT $1,$2,$3,%s,$5,statement_timestamp()%s%s FROM (SELECT $4::jsonb r) s
  ON CONFLICT %s DO UPDATE SET
   %s=excluded.%s,%s,revision=excluded.revision,synced_at=excluded.synced_at,
   deleted_at=NULL%s%s
  WHERE replica.observation_is_current(c.revision,excluded.revision,NULL,NULL)
  RETURNING id`,
		t.Table(), column, payloadColumns, extraColumns, typed.columns, payloadValues, extraValues, typed.values,
		conflict, column, column, payloadUpdate, extraUpdate, typed.assignments)
}

// childOf returns the table of a child resource and its parent column.
func (r Resource) childOf() (*Table, string, error) {
	t := r.table()
	if err := t.registered(); err != nil {
		return nil, "", err
	}
	if t.Parent.Name == "" {
		return nil, "", telemetry.NewCause("child resource has no registered parent")
	}
	column, ok := t.ParentColumn()
	if !ok {
		return nil, "", telemetry.NewCause("child resource has no registered parent relation")
	}
	return t, column, nil
}

// storeChildPage replaces one page of the children of one parent. The parent's
// revision fences a collection that started before a newer parent observation.
// A complete collection counts the children that it did not return, and its
// source says when they are deleted.
func (r Resource) storeChildPage(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64,
	page ListPage, complete bool, collection childCollection) error {
	t, column, err := r.childOf()
	if err != nil {
		return err
	}
	if collection.pending && !collection.listed {
		// The pending flag compares the list item of two collections.
		return telemetry.NewCause("child collection tracks a detail without its list item")
	}
	localID, ok, err := resolveChildParent(ctx, tx, t, account, parentID, parentRevision, revision, collection.parentCheck)
	if err != nil || !ok {
		return err
	}
	// The page applied, so the parent row observes this collection now (D0079). A
	// page that a newer parent observation fenced above sets nothing.
	if err := t.markObservedCollection(ctx, tx, account, parentID, revision); err != nil {
		return err
	}
	key := fmt.Sprint("child ", collection.detail, collection.listed, collection.pending, collection.parentKey, collection.noMisses, collection.identityReference != nil)
	statement := t.compiled(key, func() string { return t.childSQL(column, collection) })
	// Validate the whole page before storing a row: a repeated identity is a
	// malformed answer, and half of it must not replace the collection.
	items := make([]fields, len(page.Items))
	ids := make([]int64, len(page.Items))
	for i, body := range page.Items {
		item, id, err := collection.identify(body)
		if err != nil {
			return err
		}
		if slices.Contains(ids[:i], id) {
			return telemetry.NewCause("duplicate child identity")
		}
		items[i], ids[i] = item, id
	}
	for i, body := range page.Items {
		args := []any{account, ids[i], localID, body, revision}
		if collection.identityReference != nil {
			value, err := decoded.ReferenceOf(items[i]["id"])
			if err != nil || value.ID() <= 0 {
				return telemetry.NewCause("invalid child reference identity")
			}
			target, err := StoreReference(ctx, tx, account, collection.identityReference.Target.Name, revision, value, false)
			if err != nil {
				return err
			}
			args = append(args, target)
		}
		var rowID int64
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
	if collection.noMisses {
		return retireOlder(ctx, tx, r, column, account, localID, revision)
	}
	if err := retireChildren(ctx, tx, r, column, "olist_id", account, localID, revision, ids, collection.source, collection.retire); err != nil {
		return err
	}
	if collection.parentCheck == "" {
		return nil
	}
	_, err = tx.Exec(ctx, `UPDATE `+t.Parent.Table()+` SET `+collection.parentCheck+`_checked_at=statement_timestamp(),
  `+collection.parentCheck+`_revision=$2 WHERE id=$1`, localID, revision)
	return err
}

// replaceChildLinks replaces the positional rows of one child collection and
// refuses a record that supplies the same identity twice.
func (r Resource) replaceChildLinks(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64,
	rows []json.RawMessage, source observationSource, write childLinkWriter) error {
	identities := make(map[int64]bool, len(rows))
	return r.replaceOrdinalRows(ctx, tx, account, parentID, parentRevision, revision, rows, source,
		func(ctx context.Context, tx Tx, account string, parentID, ordinal, revision int64, body []byte) (bool, error) {
			// The identity is normalized first: 7 and "7" are the same.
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
		})
}

// replaceOrdinalRows replaces the rows of one collection whose position in the
// parent is their key. It applies the same parent fence as storeChildPage. A
// record that names no row of its own keeps no position, so the row that held
// that position retires.
func (r Resource) replaceOrdinalRows(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64,
	rows []json.RawMessage, source observationSource, write childLinkWriter) error {
	t, column, err := r.childOf()
	if err != nil {
		return err
	}
	localID, keep, err := resolveChildParent(ctx, tx, t, account, parentID, parentRevision, revision, "")
	if err != nil || !keep {
		return err
	}
	// The rows applied, so the parent row observes this collection now (D0079).
	if err := t.markObservedCollection(ctx, tx, account, parentID, revision); err != nil {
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
	switch {
	case t.rows&hardDelete != 0:
		_, err := tx.Exec(ctx, `DELETE FROM `+t.Table()+` WHERE `+column+`=$1 AND ordinal >= $2`, localID, len(rows))
		return err
	case t.rows&noMisses != 0:
		return retireOlder(ctx, tx, r, column, account, localID, revision)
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
// children keep no miss count. Their own rules delete at once (contact types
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

// tombstoneAfterMisses makes the second complete list observation without a
// child delete it.
const tombstoneAfterMisses = 1

// misses is the number of earlier observations that must already miss a row
// before this one deletes it.
func (s observationSource) misses() int {
	if s == authoritativeObservation {
		return 0
	}
	return tombstoneAfterMisses
}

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

// retireOlder deletes the rows that a complete snapshot did not write again.
func retireOlder(ctx context.Context, tx Tx, child Resource, parentColumn, account string, parentID, revision int64) error {
	_, err := tx.Exec(ctx, `UPDATE `+child.Table()+` SET deleted_at=statement_timestamp(),revision=$3
 WHERE account_id=$1 AND `+parentColumn+`=$2 AND revision<$3 AND deleted_at IS NULL`, account, parentID, revision)
	return err
}

// resolveChildParent returns the local key of the parent row that a collection
// describes. A false result means a newer observation owns the parent, so the
// collection is skipped.
func resolveChildParent(ctx context.Context, tx Tx, t *Table, account string, parentID, parentRevision, revision int64,
	parentCheck string) (int64, bool, error) {
	if err := lockResource(ctx, tx, account); err != nil {
		return 0, false, err
	}
	if t.Parent == Products {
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
	err := tx.QueryRow(ctx, `SELECT id,revision,`+checkColumn+` FROM `+t.Parent.Table()+`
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

// markObservedCollection marks the owned collection of a child, when the parent
// declares one with an observation, with the revision of the response (D0079).
func (t *Table) markObservedCollection(ctx context.Context, tx Tx, account string, parentID, revision int64) error {
	collection, ok := t.Parent.table().Collection(t.Resource)
	if !ok || collection.Column == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE `+t.Parent.Table()+` SET `+
		collection.ObservationColumn("checked_at")+`=statement_timestamp(),`+
		collection.ObservationColumn("revision")+`=$3 WHERE account_id=$1 AND olist_id=$2`,
		account, parentID, revision)
	return err
}

func (c Collection) read(item fields) ([]json.RawMessage, bool, error) {
	if c.strict {
		return ownedRows(rawAt(item, c.path), c.AbsentEmpty)
	}
	rows, err := decoded.CollectionOf(rawAt(item, c.path), nil)
	return rows.Rows(), rows.Present(), err
}

// storeCollections replaces each declared collection that the response carries.
// Only a carried collection sets its observation and replaces its rows (D0079).
func (t *Table) storeCollections(ctx context.Context, tx Tx, r record) error {
	for _, c := range t.Collections {
		if c.path == "" || !r.detail && !c.onList {
			continue
		}
		rows, present, err := c.read(r.item)
		if err != nil {
			return err
		}
		if !present {
			continue
		}
		if c.prepare != nil {
			if rows, err = c.prepare(rows); err != nil {
				return err
			}
		}
		source := detailSource(r.detail || c.whole)
		write := c.write
		if write == nil {
			write = c.Child.table().writeRow
		}
		switch {
		case c.keyed != nil:
			err = c.Child.storeChildPage(ctx, tx, r.account, r.id, r.revision, r.revision, ListPage{Items: rows}, true, *c.keyed)
		case c.IDIsData:
			err = c.Child.replaceOrdinalRows(ctx, tx, r.account, r.id, r.revision, r.revision, rows, source, write)
		default:
			err = c.Child.replaceChildLinks(ctx, tx, r.account, r.id, r.revision, r.revision, rows, source, write)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
