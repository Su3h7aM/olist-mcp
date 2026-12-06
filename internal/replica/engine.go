package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// rowLink names one reference of a row that its parent keys by position: the
// payload key that carries the referenced record and the column that holds it.
// A link without a column names a catalogue record, a product or a service.
type rowLink struct {
	column, key string
	target      Resource
	// kind reads the item type that decides between a product and a service.
	kind bool
}

func catalogueRow(key string) rowLink { return rowLink{key: key, kind: true} }

func plainLink(column, key string, target Resource) rowLink {
	return rowLink{column: column, key: key, target: target}
}

// rowOpt tunes ordinalRow. unscopedKey keys the conflict by (parent, ordinal), for
// a table whose unique index leaves the account out.
type rowOpt int

const (
	observedRow  rowOpt = 0
	snapshotRows rowOpt = 1 << iota
	unscopedKey
	// scalarRows lets a row be a bare value, such as a form code.
	scalarRows
)

var (
	errChildEntry   = telemetry.NewCause("invalid child collection entry")
	snapshotWriters sync.Map
)

// snapshotWriter returns the shared writer of the snapshot rows of a child.
func (child Resource) snapshotWriter(opts rowOpt) childLinkWriter {
	key := struct {
		name string
		opts rowOpt
	}{child.Name, opts}
	if write, ok := snapshotWriters.Load(key); ok {
		return write.(childLinkWriter)
	}
	write := child.ordinalRow(errChildEntry, snapshotRows|opts)
	snapshotWriters.Store(key, write)
	return write
}

// ordinalRow returns the writer of one row of a collection that has no Olist
// identity, keyed by (account, parent, ordinal). A key that the record omits keeps
// the stored reference and a present 0 or null clears it. A snapshot row takes
// every typed value of the new record, because the position is its only identity;
// any other row keeps the stored value of a field that the record omits.
func (child Resource) ordinalRow(invalid error, opts rowOpt, links ...rowLink) childLinkWriter {
	snapshot := opts&snapshotRows != 0
	statement := sync.OnceValue(func() string {
		spec := child.spec()
		parent, _ := spec.ParentColumn()
		columns, values, assignments := "", "", ""
		next := 6
		for _, link := range links {
			names := []string{link.column}
			if link.column == "" {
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
		if opts&unscopedKey != 0 {
			conflict = "(" + parent + ",ordinal)"
		}
		typedColumns, typedValues, typedAssignments := "", "", ""
		if snapshot {
			typed := projectInsert(spec.typedFields)
			typedColumns, typedValues, typedAssignments = typed.columns, typed.values, snapshotAssignments(spec.typedFields, "c")
		} else {
			typed := projectFields(spec.typedFields, true, "c", "raw")
			typedColumns, typedValues, typedAssignments = typed.columns, typed.values, typed.assignments
		}
		return `INSERT INTO ` + child.Table() + ` AS c
 (account_id,` + parent + `,ordinal,raw,revision,synced_at,missed_scans` + columns + typedColumns + `)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0` + values + typedValues + ` FROM (SELECT $4::jsonb r) item
 ON CONFLICT ` + conflict + ` DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + assignments + typedAssignments + `
 WHERE replica.observation_is_current(c.revision,excluded.revision,NULL,NULL)`
	})
	return func(ctx context.Context, tx Tx, account string, parentID, ordinal, revision int64, body []byte) (bool, error) {
		var entry fields
		if opts&scalarRows == 0 {
			var err error
			if entry, err = decodeObject(body, invalid); err != nil {
				return false, err
			}
		}
		args := []any{account, parentID, ordinal, json.RawMessage(body), revision}
		for _, link := range links {
			value, err := olistReference(entry[link.key])
			if err != nil {
				return false, err
			}
			if link.column != "" {
				key, err := StoreReference(ctx, tx, account, link.target.Name, revision, value, false)
				if err != nil {
					return false, err
				}
				args = append(args, key, value.Present())
				continue
			}
			kind := ""
			if link.kind {
				kind = itemType(value.Body())
			}
			found, err := storeCatalogueReference(ctx, tx, account, revision, value, kind)
			if err != nil {
				return false, err
			}
			args = append(args, found.product, found.service, value.Present())
		}
		_, err := tx.Exec(ctx, statement(), args...)
		return true, err
	}
}

// docRef is one reference column of a document row. A path is a comma-separated
// key chain; "a|b" tries the chain a, then b.
type docRef struct {
	column string
	target Resource
	// list is the path in a list item and detail the path in a detail. A path
	// that is empty means the response does not carry the reference, except that
	// an empty detail reuses list.
	list, detail string
	// optional and optionalDetail tolerate a list summary or a detail that holds
	// no identity: such a reference names no row and keeps the stored key.
	optional, optionalDetail bool
	// read replaces the lookup by path, for a reference that two keys can carry.
	read func(fields) (decoded.Reference, error)
}

func (r docRef) detailPath() string {
	if r.detail != "" {
		return r.detail
	}
	return r.list
}

func rawAt(item fields, path string) json.RawMessage {
	for _, chain := range strings.Split(path, "|") {
		node := item
		keys := strings.Split(chain, ",")
		for _, key := range keys[:len(keys)-1] {
			node = node.nested(key)
		}
		if raw := node[keys[len(keys)-1]]; raw != nil {
			return raw
		}
	}
	return nil
}

// document is the store of a table whose rows come from a list and a detail
// route, with reference columns and children of the detail.
type document struct {
	Resource
	// identify reads one record and badDetail names a refused detail: the fixed
	// descriptions that the sync persists.
	identify  func([]byte) (fields, int64, error)
	badDetail error
	refs      []docRef
	// markers marks a list that embeds the marker array of each item. staleMarkers
	// marks a list whose change invalidates the markers that a route of their own
	// returned earlier.
	markers, staleMarkers bool
	// updated reads the modification time of a list item.
	updated func(fields) (*time.Time, error)
	// merge publishes the accepted rows of a read-through page. placeApplied gives
	// a sweep position only to a row that the page wrote.
	merge, placeApplied bool
	// afterList and afterDetail store what the row owns, once the upsert wrote it.
	afterList, afterDetail func(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error
	// itemDeps adds the rows that the children of a detail need loaded first.
	itemDeps func(item fields, add func(string, json.RawMessage)) error

	list, detail func() string
}

func (d *document) init() *document {
	d.list = sync.OnceValue(func() string { return d.listSQL(d.spec().typedFields) })
	d.detail = sync.OnceValue(func() string { return d.detailSQL(d.spec().typedFields) })
	return d
}

// identifier reads one record and checks its identity, not the key set: the stored
// JSON keeps keys that the contract does not document (0109 rule 1).
func identifier(invalid error) func([]byte) (fields, int64, error) {
	return func(body []byte) (fields, int64, error) { return decodeIdentified(body, invalid) }
}

// pageDecoder reads a paged list of records that identify names.
func pageDecoder(identify func([]byte) (fields, int64, error)) func([]byte, int64, int64) (ListPage, error) {
	return func(body []byte, limit, offset int64) (ListPage, error) {
		return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
			_, id, err := identify(item)
			return id, err
		})
	}
}

func (d *document) decodePage(body []byte, limit, offset int64) (ListPage, error) {
	return pageDecoder(d.identify)(body, limit, offset)
}

func (d *document) listRefs() (refs []docRef) {
	for _, ref := range d.refs {
		if ref.list != "" {
			refs = append(refs, ref)
		}
	}
	return refs
}

// relations are the foreign keys of the reference columns, in declaration order.
func (d *document) relations() []ResourceRelation {
	relations := make([]ResourceRelation, len(d.refs))
	for i, ref := range d.refs {
		relations[i] = ResourceRelation{ref.column, ref.target}
	}
	return relations
}

// listPaths maps each reference column that a list item carries to its key.
func (d *document) listPaths() map[string]string {
	paths := make(map[string]string)
	for _, ref := range d.listRefs() {
		paths[ref.column] = ref.list
	}
	return paths
}

func (d *document) listSQL(typedFields []typedField) string {
	typed := projectFields(typedFields, false, "p", "list_item")
	var columns, values, assign, markerColumns, markerValues, markerAssign, current string
	next := 5
	current = "NULL,NULL"
	if d.updated != nil {
		columns, values = ",olist_updated_at", ",$5"
		assign = ",olist_updated_at=COALESCE(excluded.olist_updated_at,p.olist_updated_at)"
		current = "p.olist_updated_at,excluded.olist_updated_at"
		next++
	}
	for _, ref := range d.listRefs() {
		columns += "," + ref.column
		values += ",$" + strconv.Itoa(next)
		assign += "," + referenceAssignment("p", ref.column, "list_item", ref.list)
		next++
	}
	returning := "p.revision"
	if d.staleMarkers {
		markerAssign = `,markers_present=CASE WHEN (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)
   AND p.markers_revision < excluded.list_revision THEN false ELSE p.markers_present END`
	}
	if d.markers {
		n := strconv.Itoa(next)
		markerColumns, markerValues = ",markers_present,markers_revision", ",$"+n+",CASE WHEN $"+n+" THEN $4::bigint END"
		markerAssign = `,markers_present=CASE WHEN p.markers_revision > excluded.list_revision THEN p.markers_present
   WHEN excluded.markers_present THEN true
   WHEN p.list_item IS DISTINCT FROM excluded.list_item THEN false ELSE p.markers_present END,
  markers_revision=GREATEST(p.markers_revision,excluded.markers_revision)`
		returning += ", p.markers_revision IS NOT DISTINCT FROM $4"
	}
	return `INSERT INTO ` + d.Table() + ` AS p
 (account_id,olist_id,list_item,list_revision,revision,detail_pending` + columns + markerColumns + typed.columns + `)
 SELECT $1,$2,$3,$4::bigint,$4::bigint,true` + values + markerValues + typed.values + ` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,
  reference_item=CASE WHEN p.detail IS NULL OR p.deleted_at IS NOT NULL THEN NULL ELSE p.reference_item END,
  revision=GREATEST(p.revision,excluded.revision),
  detail_pending=p.detail_pending OR (p.revision < excluded.revision AND (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)),
  synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + assign + markerAssign + typed.assignments + `
 WHERE (p.deleted_at IS NULL OR p.revision < excluded.revision)
  AND replica.observation_is_current(COALESCE(p.list_revision,0),excluded.list_revision,` + current + `)
 RETURNING ` + returning
}

func (d *document) detailSQL(typedFields []typedField) string {
	typed := projectFields(typedFields, true, "p", "detail")
	var columns, values, assign string
	for i, ref := range d.refs {
		columns += "," + ref.column
		values += ",$" + strconv.Itoa(5+2*i)
		assign += "," + ref.column + "=CASE WHEN $" + strconv.Itoa(6+2*i) + " THEN excluded." + ref.column + " ELSE p." + ref.column + " END"
	}
	return `INSERT INTO ` + d.Table() + ` AS p (account_id,olist_id,detail,revision,detail_checked_at` + columns + typed.columns + `)
 SELECT $1,$2,$3,$4,statement_timestamp()` + values + typed.values + ` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  detail=excluded.detail,reference_item=NULL,revision=excluded.revision,synced_at=excluded.synced_at,
  deleted_at=NULL,missed_scans=0,detail_pending=false,detail_checked_at=excluded.detail_checked_at` + assign + typed.assignments + `
 WHERE replica.observation_is_current(p.revision,excluded.revision,NULL,NULL)
 RETURNING id`
}

// references reads the references that a list item or a detail carries, in the
// order of the columns. A detail carries all of them.
func (d *document) references(item fields, detail bool) ([]reference, error) {
	refs := make([]reference, 0, len(d.refs))
	for _, ref := range d.refs {
		var value decoded.Reference
		var err error
		switch {
		case !detail && ref.list == "":
			continue
		case detail && ref.read != nil:
			value, err = ref.read(item)
		default:
			path, optional := ref.list, ref.optional
			if detail {
				path, optional = ref.detailPath(), ref.optionalDetail
			}
			if optional {
				value, err = olistReferenceOptional(rawAt(item, path))
			} else {
				value, err = olistReference(rawAt(item, path))
			}
		}
		if err != nil {
			return nil, err
		}
		refs = append(refs, reference{column: ref.column, resource: ref.target.Name, value: value})
	}
	return refs, nil
}

func (d *document) storeList(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	for i, body := range page.Items {
		item, id, err := d.identify(body)
		if err != nil {
			return err
		}
		args := []any{account, id, body, revision}
		if d.updated != nil {
			updated, err := d.updated(item)
			if err != nil {
				return err
			}
			args = append(args, updated)
		}
		refs, err := d.references(item, false)
		if err != nil {
			return err
		}
		for _, ref := range refs {
			key, err := ref.store(ctx, tx, account, revision)
			if err != nil {
				return err
			}
			args = append(args, key)
		}
		var markers json.RawMessage
		var observed bool
		if d.markers {
			markers = item["marcadores"]
			if _, observed, err = ownedRows(markers, false); err != nil {
				return err
			}
			args = append(args, observed)
		}
		var parentRevision int64
		var markersApplied bool
		dest := []any{&parentRevision}
		if d.markers {
			dest = append(dest, &markersApplied)
		}
		err = tx.QueryRow(ctx, d.list(), args...).Scan(dest...)
		applied := !errors.Is(err, pgx.ErrNoRows)
		if err != nil && applied {
			return err
		}
		if applied && observed && markersApplied {
			if err := d.storeMarkerRows(ctx, tx, account, id, parentRevision, revision, markers, authoritativeObservation); err != nil {
				return err
			}
		}
		if applied && d.afterList != nil {
			if err := d.afterList(ctx, tx, account, id, revision, item); err != nil {
				return err
			}
		}
		if scan != 0 && (applied || !d.placeApplied) {
			if err := d.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	if d.merge {
		return d.mergeListPage(ctx, tx, account, page, revision, scan)
	}
	return nil
}

func (d *document) storeDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := d.identify(body)
	if err != nil || id != upstreamID {
		return d.badDetail
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	args := []any{account, id, body, revision}
	refs, err := d.references(item, true)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		key, err := ref.store(ctx, tx, account, revision)
		if err != nil {
			return err
		}
		args = append(args, key, ref.value.Present())
	}
	var rowID int64
	err = tx.QueryRow(ctx, d.detail(), args...).Scan(&rowID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || d.afterDetail == nil {
		return err
	}
	return d.afterDetail(ctx, tx, account, id, revision, item)
}

// dependencies lists the reference rows that a detail needs loaded first.
func (d *document) dependencies(body []byte) ([]Dependency, error) {
	item, _, err := d.identify(body)
	if err != nil {
		return nil, err
	}
	var deps []Dependency
	seen := make(map[Dependency]bool)
	add := func(resource string, raw json.RawMessage) {
		value, err := olistReference(raw)
		if dep := (Dependency{resource, value.ID()}); err == nil && dep.ID > 0 && !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	refs, err := d.references(item, true)
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		add(ref.resource, ref.value.Body())
	}
	if d.itemDeps != nil {
		return deps, d.itemDeps(item, add)
	}
	return deps, nil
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

func referenceListID(item []byte) (int64, error) {
	id := ReferenceID(item)
	if id <= 0 {
		return 0, telemetry.NewCause("invalid reference identity")
	}
	return id, nil
}

func decodeReferencePage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, referenceListID)
}

// decodeReferenceArray reads the unpaginated list of a reference resource. The
// contract documents no response schema for some of these lists, so a bare array
// and an object that holds the records in itens are both accepted.
func (r Resource) decodeReferenceArray(body []byte, _, offset int64) (ListPage, error) {
	return decodeResourceList(r.Name, body, offset, referenceListID)
}

func (r Resource) storeStandaloneReferencePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return r.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, nil)
}

func (r Resource) storeAlternateReferencePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return r.storeLinkedReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, nil, nil, AlternateRoute)
}

// referencePayload names the column that holds a record that a reference
// store saves: the detail, an embedded reference, or raw for a resource without
// a list route.
func (spec ResourceSpec) referencePayload(detail bool) (string, error) {
	switch {
	case spec.StoresRaw():
		return "raw", nil
	case !detail:
		return "reference_item", nil
	case spec.Detail.Operation == "":
		return "", telemetry.NewCause("reference resource has no detail route")
	}
	return "detail", nil
}

// referenceUpdate merges an observation into the stored value of the same
// column. Forms can carry fields that another observation of the same ID omits,
// so a detail keeps them. A carrier fills a missing contact name without
// replacing the other contact fields.
func (spec ResourceSpec) referenceUpdate(column string, contactIdentity bool) string {
	stored, observed := "r0."+column, "excluded."+column
	switch {
	case contactIdentity:
		return observed + " || COALESCE(" + stored + ",'{}'::jsonb)"
	case spec.mergeReferencePayloads:
		return "CASE WHEN " + observed + " IS NULL THEN " + stored + " ELSE COALESCE(" + stored + ",'{}'::jsonb) || " + observed + " END"
	}
	return observed
}

type referenceObservation func(context.Context, Tx, string, int64, int64, []byte) error

// requiredLink holds the link columns of which every listed row needs one. The
// first insert of the row must carry it, so it cannot wait for a
// referenceObservation.
type requiredLink struct {
	columns []string
	// resolve returns one local key for each column and creates the reference row
	// of a target that is not replicated yet.
	resolve func(ctx context.Context, tx Tx, account string, revision int64, body []byte) ([]*int64, error)
}

func (r Resource) storeReferenceSweep(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64,
	identify func([]byte) (int64, error), observe referenceObservation) error {
	return r.storeLinkedReferenceSweep(ctx, tx, account, page, revision, scan, identify, nil, observe, PrimaryRoute)
}

func (r Resource) storeLinkedReferenceSweep(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64,
	identify func([]byte) (int64, error), link *requiredLink, observe referenceObservation, route ListRoute) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	// Keep a dedicated detail when the list has only a summary. A list can
	// revive a tombstone, but the old detail no longer proves freshness.
	columns, values, detail := "", "", ""
	spec, _ := ResourceByName(r.Name)
	if route == AlternateRoute && spec.Detail.Store != nil {
		// The first summary of the alternate route is a change when it adds to or
		// differs from the record that the row holds.
		first := "COALESCE(r0.detail,r0.list_item,r0.reference_item) IS DISTINCT FROM excluded.alternate_list_item"
		if spec.mergeReferencePayloads {
			stored := "COALESCE(r0.list_item,'{}'::jsonb) || COALESCE(r0.detail,'{}'::jsonb) || COALESCE(r0.reference_item,'{}'::jsonb)"
			first = "(" + stored + ") IS DISTINCT FROM (" + stored + " || excluded.alternate_list_item)"
		}
		columns, values = ",detail_pending", ",true"
		detail = `,detail_pending=CASE WHEN r0.revision > excluded.revision THEN r0.detail_pending
 ELSE r0.detail_pending OR NOT r0.detail_loaded OR r0.deleted_at IS NOT NULL
  OR CASE WHEN r0.alternate_list_item IS NULL THEN ` + first + `
   ELSE r0.alternate_list_item IS DISTINCT FROM excluded.alternate_list_item END END,
 detail=CASE WHEN r0.deleted_at IS NULL THEN r0.detail END`
	} else if spec.Detail.Store != nil {
		columns, values = ",detail_pending", ",true"
		firstList := ""
		if spec.Detail.Related != nil {
			// A dependency can load detail before the first list, without its related reads.
			firstList = " OR r0.list_item IS NULL"
		}
		detail = `,detail_pending=CASE WHEN r0.revision > excluded.revision THEN r0.detail_pending
 ELSE r0.detail_pending OR NOT r0.detail_loaded OR r0.deleted_at IS NOT NULL` + firstList + ` OR
  (r0.list_item IS NOT NULL AND r0.list_item IS DISTINCT FROM excluded.list_item) END,
 detail=CASE WHEN r0.deleted_at IS NULL THEN r0.detail END`
	} else if spec.Detail.Operation != "" {
		// A dependency loads this detail. A revived tombstone no longer has it.
		detail = ",detail=CASE WHEN r0.deleted_at IS NULL THEN r0.detail END"
	}
	fields := spec.typedFields
	typed := projectFields(fields, false, "r0", "list_item")
	linkColumn, linkValue, linkUpdate := "", "", ""
	if link != nil {
		for i, column := range link.columns {
			linkColumn += "," + column
			linkValue += ",$" + strconv.Itoa(5+i)
			// A newer observation of the row keeps its link.
			linkUpdate += "," + column + "=CASE WHEN r0.revision > excluded.revision THEN r0." + column +
				" ELSE excluded." + column + " END"
		}
	}
	// The list replaces what the row holds beyond its observations, unless the
	// row keeps a loaded detail. Forms keep every observed key.
	referenceUpdate := "reference_item=CASE WHEN r0.detail_loaded AND r0.deleted_at IS NULL THEN r0.reference_item END,"
	if spec.mergeReferencePayloads {
		referenceUpdate = ""
	}
	listColumns, listValues := ",list_item,list_revision", ",r,$4"
	listUpdate := "list_item=excluded.list_item,list_revision=excluded.list_revision,"
	if route == AlternateRoute {
		// list_item marks a listed row. Until the primary route lists the row,
		// it holds the alternate summary. list_revision stays with the primary
		// route, so an alternate page cannot fence a primary observation.
		listColumns, listValues = ",list_item,alternate_list_item,alternate_list_revision", ",r,r,$4"
		listUpdate = `list_item=CASE WHEN r0.list_revision IS NULL THEN excluded.list_item ELSE r0.list_item END,
 alternate_list_item=excluded.alternate_list_item,alternate_list_revision=excluded.alternate_list_revision,`
	}
	statement := `INSERT INTO ` + r.Table() + ` AS r0 (account_id,olist_id,revision` + listColumns + columns + typed.columns + linkColumn + `)
 SELECT $1,$2,$4` + listValues + values + typed.values + linkValue + ` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 ` + listUpdate + referenceUpdate + `
 detail_loaded=r0.detail_loaded AND r0.deleted_at IS NULL,
 revision=GREATEST(r0.revision,excluded.revision),synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + detail + selectedAssignments(fields, "r0") + linkUpdate + `
 WHERE (r0.deleted_at IS NULL OR r0.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(r0.` + route.revision + `,0),excluded.` + route.revision + `,NULL,NULL)`
	for i, body := range page.Items {
		id, err := identify(body)
		if err != nil {
			return err
		}
		args := []any{account, id, body, revision}
		if link != nil {
			target, err := link.resolve(ctx, tx, account, revision, body)
			if err != nil {
				return err
			}
			for _, key := range target {
				args = append(args, key)
			}
		}
		if _, err := tx.Exec(ctx, statement, args...); err != nil {
			return err
		}
		if observe != nil {
			if err := observe(ctx, tx, account, id, revision, body); err != nil {
				return err
			}
		}
		if scan != 0 {
			if err := r.setRoutePosition(ctx, tx, account, route, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// PageSize is the page size of every list read.
const PageSize = 100

// Observed names what Observe stored. Stage is the stage of the sync that owns the
// kind of response, and Offset is the offset of a list page.
type Observed struct {
	Stage  string
	Offset *int64
}

const (
	StageList      = "list"
	StageDetail    = "detail"
	StageReference = "reference"
	StageMarkers   = "markers"
)

// Observe stores one successful response of a read that no sync job made: a list
// page, a detail or a marker list. A response that no resource owns, or that its
// request parameters make partial, stores nothing.
func Observe(ctx context.Context, tx pgx.Tx, account, operation string, id, revision int64, params url.Values, body []byte) (Observed, error) {
	var out Observed
	for _, spec := range registry {
		switch {
		case spec.ListOperation != "" && (operation == spec.ListOperation || operation == spec.AlternateListOperation) && spec.StoreParentPage == nil:
			// A list that names its parent needs a sweep of every parent, and no
			// account-wide page or sweep table exists for it.
			out.Stage = StageList
			value, _ := strconv.ParseInt(params.Get("offset"), 10, 64)
			out.Offset = &value
			if operation == ListProducts && params.Has("idListaPreco") {
				spec.StorePage = storePriceListReferences
			}
			if operation == ListPayables && len(params) != pagingParameters(params) {
				return out, nil
			}
			return out, spec.observePage(ctx, tx, account, revision, params, body, spec.ListRoute(operation))
		case spec.Detail.Operation != "" && (operation == spec.Detail.Operation || operation == spec.AlternateDetailOperation) &&
			(spec.Detail.Store != nil || spec.Reference) && len(params) == 0:
			out.Stage = StageReference
			if spec.Detail.Store != nil {
				out.Stage = StageDetail
			}
			return out, spec.ObserveDetail(ctx, tx, account, id, revision, body)
		case operation == spec.MarkerOperation && spec.StoreMarkers != nil && len(params) == 0:
			out.Stage = StageMarkers
			return out, spec.StoreMarkers(ctx, tx, account, id, revision, body)
		}
	}
	return out, nil
}

// ObserveDetail stores a detail that a caller read. A reference resource without a
// detail stage keeps the record as a reference.
func (spec ResourceSpec) ObserveDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	if spec.Detail.Store != nil {
		return spec.Detail.Store(ctx, tx, account, id, revision, body)
	}
	if ReferenceID(body) != id {
		return telemetry.NewCause("replica reference ID does not match request")
	}
	_, err := StoreRecord(ctx, tx, account, spec.Name, revision, body, true)
	return err
}

func (spec ResourceSpec) observePage(ctx context.Context, tx pgx.Tx, account string, revision int64, params url.Values, body []byte, route ListRoute) error {
	limit, offset := int64(PageSize), int64(0)
	for name, dst := range map[string]*int64{"limit": &limit, "offset": &offset} {
		if raw := params[name]; len(raw) != 0 {
			value, err := strconv.ParseInt(raw[0], 10, 64)
			if len(raw) != 1 || err != nil {
				return nil
			}
			*dst = value
		}
	}
	if limit < 1 || limit > PageSize || offset < 0 {
		return nil
	}
	page, err := spec.DecodePage(body, limit, offset)
	if err != nil {
		return err
	}
	// A complete page publishes only the route that returned it.
	var scan int64
	complete := spec.PartitionFilter == "" && offset == 0 && (spec.Unpaginated || !page.TotalUnknown && page.Page.Total <= limit) && len(params) == pagingParameters(params)
	if complete {
		if complete, err = spec.HoldsWholeList(ctx, tx, account); err != nil {
			return err
		}
	}
	if complete {
		started, err := spec.StartReadSweep(ctx, tx, account, revision, route)
		if err != nil {
			return err
		}
		if started {
			scan = revision
		}
	}
	store := spec.StorePage
	if route == AlternateRoute {
		store = spec.StoreAlternatePage
	}
	if err := store(ctx, tx, account, page, revision, scan, false); err != nil {
		return err
	}
	if scan != 0 {
		if err := spec.CompleteRouteSweep(ctx, tx, account, scan, page.Page.Total, route); err != nil {
			return err
		}
		if route == AlternateRoute {
			return nil
		}
		return spec.ObserveList(ctx, tx, account, nil)
	}
	return nil
}

func pagingParameters(params url.Values) int {
	count := 0
	for _, name := range []string{"limit", "offset"} {
		if params.Has(name) {
			count++
		}
	}
	return count
}
