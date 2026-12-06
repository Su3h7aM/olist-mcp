package replica

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// document is the store of a table whose rows have a list shape and a detail
// shape, with reference columns that the upserts write.
type document struct {
	t *Table
	// identify reads one record and badDetail names a refused detail: the fixed
	// descriptions that the sync persists.
	identify  func([]byte) (fields, int64, error)
	badDetail error
	// markers marks a list that embeds the marker array of each item. staleMarkers
	// marks a list whose change invalidates the markers that a route of their own
	// returned earlier.
	markers, staleMarkers bool
	// updated reads the modification time of a list item.
	updated func(fields) (*time.Time, error)
	// merge publishes the accepted rows of a read-through page. placeApplied gives
	// a sweep position only to a row that the page wrote.
	merge, placeApplied bool
	// itemDeps adds the rows that the children of a detail need loaded first.
	itemDeps func(item fields, add func(string, json.RawMessage)) error
	// The rest extend the shared statements. listRevision replaces the revision
	// that a list gives the row.
	listRevision, listSet, listWhere string
	detailSet, detailWhere           string
	// extra are detail columns that detailValues reads; a false result skips the
	// detail.
	extra        []string
	detailValues func(context.Context, Tx, string, int64, fields) ([]any, bool, error)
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

// refs are the reference columns that a list item or a detail carries.
func (d *document) refs(detail bool) []ResourceRelation {
	return slices.DeleteFunc(slices.Clone(d.t.Relations), func(r ResourceRelation) bool { return r.path(detail) == "" })
}

// references reads the references of one response, in the order of refs.
func (d *document) references(item fields, detail bool) ([]reference, error) {
	var out []reference
	for _, r := range d.refs(detail) {
		value, err := r.value(item, detail)
		if err != nil {
			return nil, err
		}
		out = append(out, reference{r, value})
	}
	return out, nil
}

func (d *document) listSQL() string {
	typed := projectFields(d.t.typedFields, false, "p", "list_item")
	var columns, values, assign, markerColumns, markerValues, markerAssign string
	next, current := 5, "NULL,NULL"
	if d.updated != nil {
		columns, values = ",olist_updated_at", ",$5"
		assign = ",olist_updated_at=COALESCE(excluded.olist_updated_at,p.olist_updated_at)"
		current = "p.olist_updated_at,excluded.olist_updated_at"
		next++
	}
	for _, r := range d.refs(false) {
		columns += "," + r.Column
		values += ",$" + strconv.Itoa(next)
		assign += "," + referenceAssignment("p", r.Column, "list_item", r.list)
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
	revision := d.listRevision
	if revision == "" {
		revision = "GREATEST(p.revision,excluded.revision)"
	}
	return `INSERT INTO ` + d.t.Table() + ` AS p
 (account_id,olist_id,list_item,list_revision,revision,detail_pending` + columns + markerColumns + typed.columns + `)
 SELECT $1,$2,$3,$4::bigint,$4::bigint,true` + values + markerValues + typed.values + ` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,
  reference_item=CASE WHEN p.detail IS NULL OR p.deleted_at IS NOT NULL THEN NULL ELSE p.reference_item END,
  revision=` + revision + `,
  detail_pending=p.detail_pending OR (p.revision < excluded.revision AND (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)),
  synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + d.listSet + assign + markerAssign + typed.assignments + `
 WHERE ` + d.listWhere + `(p.deleted_at IS NULL OR p.revision < excluded.revision)
  AND replica.observation_is_current(COALESCE(p.list_revision,0),excluded.list_revision,` + current + `)
 RETURNING ` + returning
}

func (d *document) detailSQL() string {
	typed := projectFields(d.t.typedFields, true, "p", "detail")
	var columns, values, assign string
	next := 5
	for _, r := range d.refs(true) {
		columns += "," + r.Column
		values += ",$" + strconv.Itoa(next)
		assign += "," + r.Column + "=CASE WHEN $" + strconv.Itoa(next+1) + " THEN excluded." + r.Column + " ELSE p." + r.Column + " END"
		next += 2
	}
	for _, column := range d.extra {
		columns += "," + column
		values += ",$" + strconv.Itoa(next)
		assign += "," + column + "=excluded." + column
		next++
	}
	if d.detailValues != nil {
		columns, values = columns+",detail_loaded", values+",true"
	}
	where := d.detailWhere
	if where == "" {
		where = "replica.observation_is_current(p.revision,excluded.revision,NULL,NULL)"
	}
	return `INSERT INTO ` + d.t.Table() + ` AS p (account_id,olist_id,detail,revision,detail_checked_at` + columns + typed.columns + `)
 SELECT $1,$2,$3,$4,statement_timestamp()` + values + typed.values + ` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  detail=excluded.detail,reference_item=NULL,revision=excluded.revision,synced_at=excluded.synced_at,
  deleted_at=NULL,missed_scans=0,detail_pending=false,detail_checked_at=excluded.detail_checked_at` + d.detailSet + assign + typed.assignments + `
 WHERE ` + where + `
 RETURNING id`
}

func (d *document) storeList(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	statement := d.t.compiled("list", d.listSQL)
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
		var observed, markersApplied bool
		var parentRevision int64
		dest := []any{&parentRevision}
		if d.markers {
			markers = item["marcadores"]
			if _, observed, err = ownedRows(markers, false); err != nil {
				return err
			}
			args = append(args, observed)
			dest = append(dest, &markersApplied)
		}
		err = tx.QueryRow(ctx, statement, args...).Scan(dest...)
		applied := !errors.Is(err, pgx.ErrNoRows)
		if err != nil && applied {
			return err
		}
		if applied && observed && markersApplied {
			if err := d.t.storeMarkerRows(ctx, tx, account, id, parentRevision, revision, markers, authoritativeObservation); err != nil {
				return err
			}
		}
		if applied {
			if err := d.t.storeCollections(ctx, tx, record{account: account, id: id, revision: revision, item: item}); err != nil {
				return err
			}
		}
		if scan != 0 && (applied || !d.placeApplied) {
			if err := d.t.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	if d.merge {
		return d.t.mergeListPage(ctx, tx, account, page, revision, scan)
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
	if d.detailValues != nil {
		extra, ok, err := d.detailValues(ctx, tx, account, revision, item)
		if err != nil || !ok {
			return err
		}
		args = append(args, extra...)
	}
	r := record{account: account, id: id, revision: revision, body: body, item: item, detail: true}
	err = tx.QueryRow(ctx, d.t.compiled("detail", d.detailSQL), args...).Scan(&r.row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if d.t.hook != nil {
		if err := d.t.hook(ctx, tx, r); err != nil {
			return err
		}
	}
	return d.t.storeCollections(ctx, tx, r)
}

// dependencies lists the reference rows that a detail needs loaded first.
func (d *document) dependencies(body []byte) ([]Dependency, error) {
	item, _, err := d.identify(body)
	if err != nil {
		return nil, err
	}
	refs, err := d.references(item, true)
	if err != nil {
		return nil, err
	}
	var deps dependencySet
	for _, ref := range refs {
		deps.add(ref.Target.Name, ref.value.Body())
	}
	if d.itemDeps != nil {
		return deps.list, d.itemDeps(item, deps.add)
	}
	return deps.list, nil
}

// Dependency identifies an upstream resource that a detail refers to.
type Dependency struct {
	Resource string
	ID       int64
}

// dependencySet keeps each dependency once, in the order of the response.
type dependencySet struct{ list []Dependency }

func (s *dependencySet) add(resource string, raw json.RawMessage) {
	value, err := olistReference(raw)
	if dep := (Dependency{resource, value.ID()}); err == nil && dep.ID > 0 && !slices.Contains(s.list, dep) {
		s.list = append(s.list, dep)
	}
}
