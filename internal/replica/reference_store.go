package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// requiredLink holds the link columns of which every listed row needs one. The
// first insert of the row must carry it, so it cannot wait for the observation
// of the row.
type requiredLink struct {
	columns []string
	// resolve returns one local key for each column and creates the reference row
	// of a target that is not replicated yet.
	resolve func(ctx context.Context, tx Tx, account string, revision int64, body []byte) ([]*int64, error)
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

// decodeSweep reads the list of a table: a page, or the one unpaginated array.
// The contract documents no response schema for some unpaginated lists, so a
// bare array and an object that holds the records in itens are both accepted.
func (t *Table) decodeSweep(body []byte, limit, offset int64) (ListPage, error) {
	if t.Unpaginated {
		return decodeResourceList(t.Name, body, offset, t.identify)
	}
	return decodeResourcePage(body, limit, offset, t.identify)
}

func (t *Table) storePrimary(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return t.storeSweep(ctx, tx, account, page, revision, scan, PrimaryRoute)
}

func (t *Table) storeAlternate(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return t.storeSweep(ctx, tx, account, page, revision, scan, AlternateRoute)
}

// sweepSQL upserts one list item of a reference resource on one route.
func (t *Table) sweepSQL(route ListRoute) string {
	// Keep a dedicated detail when the list has only a summary. A list can
	// revive a tombstone, but the old detail no longer proves freshness.
	columns, values, detail := "", "", ""
	switch {
	case route == AlternateRoute && t.Detail.Store != nil:
		// The first summary of the alternate route is a change when it adds to or
		// differs from the record that the row holds.
		first := "COALESCE(r0.detail,r0.list_item,r0.reference_item) IS DISTINCT FROM excluded.alternate_list_item"
		if t.mergeReferencePayloads {
			stored := "COALESCE(r0.list_item,'{}'::jsonb) || COALESCE(r0.detail,'{}'::jsonb) || COALESCE(r0.reference_item,'{}'::jsonb)"
			first = "(" + stored + ") IS DISTINCT FROM (" + stored + " || excluded.alternate_list_item)"
		}
		columns, values = ",detail_pending", ",true"
		detail = `,detail_pending=CASE WHEN r0.revision > excluded.revision THEN r0.detail_pending
 ELSE r0.detail_pending OR NOT r0.detail_loaded OR r0.deleted_at IS NOT NULL
  OR CASE WHEN r0.alternate_list_item IS NULL THEN ` + first + `
   ELSE r0.alternate_list_item IS DISTINCT FROM excluded.alternate_list_item END END,
 detail=CASE WHEN r0.deleted_at IS NULL THEN r0.detail END`
	case t.Detail.Store != nil:
		columns, values = ",detail_pending", ",true"
		firstList := ""
		if t.Detail.Related != nil {
			// A dependency can load detail before the first list, without its related reads.
			firstList = " OR r0.list_item IS NULL"
		}
		detail = `,detail_pending=CASE WHEN r0.revision > excluded.revision THEN r0.detail_pending
 ELSE r0.detail_pending OR NOT r0.detail_loaded OR r0.deleted_at IS NOT NULL` + firstList + ` OR
  (r0.list_item IS NOT NULL AND r0.list_item IS DISTINCT FROM excluded.list_item) END,
 detail=CASE WHEN r0.deleted_at IS NULL THEN r0.detail END`
	case t.Detail.Operation != "":
		// A dependency loads this detail. A revived tombstone no longer has it.
		detail = ",detail=CASE WHEN r0.deleted_at IS NULL THEN r0.detail END"
	}
	typed := projectFields(t.typedFields, false, "r0", "list_item")
	linkColumn, linkValue, linkUpdate := "", "", ""
	if t.required != nil {
		for i, column := range t.required.columns {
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
	if t.mergeReferencePayloads {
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
	return `INSERT INTO ` + t.Table() + ` AS r0 (account_id,olist_id,revision` + listColumns + columns + typed.columns + linkColumn + `)
 SELECT $1,$2,$4` + listValues + values + typed.values + linkValue + ` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 ` + listUpdate + referenceUpdate + `
 detail_loaded=r0.detail_loaded AND r0.deleted_at IS NULL,
 revision=GREATEST(r0.revision,excluded.revision),synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + detail + selectedAssignments(t.typedFields, "r0") + linkUpdate + `
 WHERE (r0.deleted_at IS NULL OR r0.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(r0.` + route.revision + `,0),excluded.` + route.revision + `,NULL,NULL)`
}

// storeSweep stores one list page of a reference resource.
func (t *Table) storeSweep(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, route ListRoute) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	statement := t.compiled("sweep "+route.name, func() string { return t.sweepSQL(route) })
	for i, body := range page.Items {
		id, err := t.identify(body)
		if err != nil {
			return err
		}
		args := []any{account, id, body, revision}
		if t.required != nil {
			keys, err := t.required.resolve(ctx, tx, account, revision, body)
			if err != nil {
				return err
			}
			for _, key := range keys {
				args = append(args, key)
			}
		}
		if _, err := tx.Exec(ctx, statement, args...); err != nil {
			return err
		}
		if err := t.observeListed(ctx, tx, record{account: account, id: id, revision: revision, body: body}); err != nil {
			return err
		}
		if scan != 0 {
			if err := t.setRoutePosition(ctx, tx, account, route, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	return nil
}

// reference is one reference column and the value that a response carries.
type reference struct {
	ResourceRelation
	// value is the decoded reference: its presence decides whether a store
	// assigns the foreign key, and only the decoder builds one.
	value decoded.Reference
}

// store keeps the row that a reference names and returns its local key.
func (ref reference) store(ctx context.Context, tx Tx, account string, revision int64) (*int64, error) {
	value := ref.value
	if ref.placeholder {
		return storeDocumentReference(ctx, tx, account, ref.Target, revision, value)
	}
	if target := ref.Target.table(); !target.Reference {
		// A target with typed rows of its own is linked only when the replica holds it:
		// a placeholder would not carry the typed columns that D0067 requires.
		if value.ID() <= 0 {
			return nil, nil
		}
		var key int64
		err := tx.QueryRow(ctx, "SELECT id FROM "+target.Table()+" WHERE account_id=$1 AND olist_id=$2", account, value.ID()).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return &key, err
	}
	if ref.nameOnly && value.ID() > 0 {
		return storeContactName(ctx, tx, account, revision, value.Body())
	}
	return StoreReference(ctx, tx, account, ref.Target.Name, revision, value, false)
}

// storeContactName keeps the identity and the name of a contact that a document
// names: its other fields belong to the document.
func storeContactName(ctx context.Context, tx Tx, account string, revision int64, body []byte) (*int64, error) {
	var contact fields
	if err := json.Unmarshal(body, &contact); err != nil {
		return nil, err
	}
	identity := fields{"id": contact["id"]}
	if name := contact["nome"]; name != nil {
		identity["nome"] = name
	}
	encoded, err := json.Marshal(identity)
	if err != nil {
		return nil, err
	}
	value, err := wholeReference(encoded)
	if err != nil {
		return nil, err
	}
	return storeReference(ctx, tx, account, Contacts.Name, revision, value, false, true)
}

// storeDocumentReference keeps the identity of a document that has a resource
// schema of its own, so the foreign key is valid; its sync loads the rest.
func storeDocumentReference(ctx context.Context, tx Tx, account string, resource Resource, revision int64, value decoded.Reference) (*int64, error) {
	id := value.ID()
	if id <= 0 {
		return nil, nil
	}
	if resource.table().Reference {
		return StoreReference(ctx, tx, account, resource.Name, revision, value, false)
	}
	var localID int64
	err := tx.QueryRow(ctx, `INSERT INTO `+resource.Table()+` AS o (account_id,olist_id,reference_item,revision,detail_pending)
 VALUES ($1,$2,$3,$4,true)
 ON CONFLICT (account_id,olist_id) DO NOTHING
 RETURNING id`, account, id, value.Body(), revision).Scan(&localID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT id FROM `+resource.Table()+` WHERE account_id=$1 AND olist_id=$2`, account, id).Scan(&localID)
	}
	return &localID, err
}

// referencePayload names the column that holds a record that a reference
// store saves: the detail, an embedded reference, or raw for a resource without
// a list route.
func (t *Table) referencePayload(detail bool) (string, error) {
	switch {
	case t.StoresRaw():
		return "raw", nil
	case !detail:
		return "reference_item", nil
	case t.Detail.Operation == "":
		return "", telemetry.NewCause("reference resource has no detail route")
	}
	return "detail", nil
}

// referenceUpdate merges an observation into the stored value of the same
// column. Forms can carry fields that another observation of the same ID omits,
// so a detail keeps them. A carrier fills a missing contact name without
// replacing the other contact fields.
func (t *Table) referenceUpdate(column string, contactIdentity bool) string {
	stored, observed := "r0."+column, "excluded."+column
	switch {
	case contactIdentity:
		return observed + " || COALESCE(" + stored + ",'{}'::jsonb)"
	case t.mergeReferencePayloads:
		return "CASE WHEN " + observed + " IS NULL THEN " + stored + " ELSE COALESCE(" + stored + ",'{}'::jsonb) || " + observed + " END"
	}
	return observed
}

// StoreRecord stores a record that a caller already holds in the shape of the
// response, such as a resource detail. The identity is validated and a text
// identity is normalized, so the record reaches the store like any reference.
func StoreRecord(ctx context.Context, tx Tx, account, resource string, revision int64, body []byte, detail bool) (*int64, error) {
	value, err := wholeReference(body)
	if err != nil {
		return nil, err
	}
	return StoreReference(ctx, tx, account, resource, revision, value, detail)
}

// ReferenceID extracts the upstream identity from a referenced record.
func ReferenceID(body []byte) int64 {
	var f fields
	_ = json.Unmarshal(body, &f)
	return f.id("id")
}

// ReferenceLoaded reports whether a dependency has a standalone detail.
func ReferenceLoaded(ctx context.Context, db Tx, account string, dep Dependency) (bool, error) {
	t := Resource{Name: dep.Resource}.table()
	if !t.Reference {
		return false, telemetry.NewCause("unknown order reference resource")
	}
	if dep.Resource == Products.Name {
		// A service has no product detail to load.
		if service, err := isService(ctx, db, account, dep.ID); err != nil || service {
			return service, err
		}
	}
	var loaded bool
	guard := ""
	if t.Detail.Store != nil {
		guard = " AND NOT detail_pending AND missed_scans=0"
	}
	err := db.QueryRow(ctx, "SELECT EXISTS (SELECT FROM "+t.Table()+" WHERE account_id=$1 AND olist_id=$2 AND detail_loaded AND deleted_at IS NULL"+guard+")", account, dep.ID).Scan(&loaded)
	return loaded, err
}

// StoreReference can fill an identity from an order or store a standalone
// record. An embedded observation cannot replace a standalone record.
func StoreReference(ctx context.Context, tx Tx, account, resource string, revision int64, value decoded.Reference, detail bool) (*int64, error) {
	return storeReference(ctx, tx, account, resource, revision, value, detail, false)
}

// recordSQL upserts one record of a reference resource that a response carries.
func (t *Table) recordSQL(detail, contactIdentity bool, payload string) string {
	typed := projectFields(t.typedFields, detail, "r0", payload)
	columns, values, assignments := typed.columns, typed.values, typed.assignments
	guard := ""
	if payload == "raw" {
		columns, values = columns+",raw", values+",r"
		assignments += ",raw=" + t.referenceUpdate("raw", contactIdentity)
	} else {
		if t.Detail.Operation != "" {
			// An embedded observation clears a detail that is no longer loaded.
			columns, values = columns+",detail", values+",CASE WHEN $5 THEN r END"
			assignments += ",detail=excluded.detail"
		}
		// An embedded observation replaces what the row holds beyond its list item
		// and detail; a detail replaces it with nothing.
		columns, values = columns+",reference_item", values+",CASE WHEN NOT $5 THEN r END"
		assignments += ",reference_item=" + t.referenceUpdate("reference_item", contactIdentity)
	}
	if t.Detail.Store != nil {
		columns += ",detail_checked_at"
		values += ",CASE WHEN $5 THEN statement_timestamp() END"
		assignments += ",detail_checked_at=CASE WHEN $5 THEN excluded.detail_checked_at ELSE r0.detail_checked_at END,detail_pending=CASE WHEN $5 THEN false ELSE r0.detail_pending END"
	}
	if t.ListOperation != "" {
		// A standalone list is stronger evidence than an order's embedded summary.
		guard = " AND ($5 OR r0.deleted_at IS NULL AND r0.list_revision IS NULL)"
		assignments += ",missed_scans=CASE WHEN $5 THEN 0 ELSE r0.missed_scans END"
	}
	if contactIdentity {
		// The carrier can fill a missing name without replacing other contact fields.
		guard += " AND r0.name IS NULL AND excluded.name IS NOT NULL"
	}
	currentUpdatedAt := "r0.olist_updated_at"
	updatedAtAssignment := "COALESCE(excluded.olist_updated_at,r0.olist_updated_at)"
	if t.Detail.UpdateField != "" {
		// List and detail timestamps can differ for the same contact. Use the
		// revision to order detail writes and keep the newest upstream timestamp.
		currentUpdatedAt = "CASE WHEN $5 THEN NULL ELSE r0.olist_updated_at END"
		updatedAtAssignment = "CASE WHEN $5 THEN GREATEST(excluded.olist_updated_at,r0.olist_updated_at) ELSE " + updatedAtAssignment + " END"
	}
	return fmt.Sprintf(`INSERT INTO %s AS r0 (account_id,olist_id,revision,detail_loaded,olist_updated_at%s)
 SELECT $1,$2,$4,$5,$6%s FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET revision=excluded.revision,
 detail_loaded=excluded.detail_loaded,synced_at=excluded.synced_at,deleted_at=NULL,
 olist_updated_at=%s%s
 WHERE (NOT r0.detail_loaded OR excluded.detail_loaded)
 AND replica.observation_is_current(r0.revision, excluded.revision, %s, excluded.olist_updated_at)%s
 RETURNING id,revision=$4`, t.Table(), columns, values, updatedAtAssignment, assignments, currentUpdatedAt, guard)
}

func storeReference(ctx context.Context, tx Tx, account, resource string, revision int64, value decoded.Reference, detail, contactIdentity bool) (*int64, error) {
	t := Resource{Name: resource}.table()
	if !t.Reference {
		return nil, telemetry.NewCause("unknown order reference resource")
	}
	invalid := telemetry.NewCause("invalid order reference")
	// An absent key, or a present reference that names no row, is no identity.
	body := value.Body()
	var f fields
	if !value.Present() || body == nil || json.Unmarshal(body, &f) != nil || f.id("id") <= 0 {
		// A negative identity is a malformed reference, not an absent one.
		if detail || f.id("id") < 0 {
			return nil, invalid
		}
		return nil, nil
	}
	id := f.id("id")
	if detail {
		if err := lockResource(ctx, tx, account); err != nil {
			return nil, err
		}
	}
	if resource == Products.Name {
		// A service is also a /produtos record. It has no product row.
		if service, err := isService(ctx, tx, account, id); err != nil || service {
			return nil, err
		}
	}
	payload, err := t.referencePayload(detail)
	if err != nil {
		return nil, err
	}
	var updated *time.Time
	if t.Detail.Store != nil && detail && t.Detail.UpdateField != "" {
		updated = referenceUpdatedAt(f, t.Detail.UpdateField)
	}
	if resource == crmSubjects.Name {
		if updated, err = crmSubjectUpdatedAt(f); err != nil {
			return nil, err
		}
	}
	statement := t.compiled(fmt.Sprint("record ", detail, contactIdentity), func() string { return t.recordSQL(detail, contactIdentity, payload) })
	var row int64
	var applied bool
	err = tx.QueryRow(ctx, statement, account, id, body, revision, detail, updated).Scan(&row, &applied)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, "SELECT id FROM "+t.Table()+" WHERE account_id=$1 AND olist_id=$2", account, id).Scan(&row)
	}
	if err != nil || !applied {
		return &row, err
	}
	r := record{account: account, id: id, row: row, revision: revision, body: body, item: f, detail: detail, linkable: true}
	if detail && t.onRecord {
		if err := t.apply(ctx, tx, r); err != nil {
			return &row, err
		}
	}
	if t.stored != nil {
		return &row, t.stored(ctx, tx, r)
	}
	return &row, nil
}

// StoreReferenceDetail stores the standalone detail of a reference resource.
func (t *Table) StoreReferenceDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	value, err := olistReference(body)
	if err != nil || id <= 0 || value.ID() != id {
		return telemetry.NewCause("invalid contact or product detail")
	}
	_, err = StoreReference(ctx, tx, account, t.Name, revision, value, true)
	return err
}

// storeStage stores a detail record and applies what it declares while the row
// still holds this observation.
func (t *Table) storeStage(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	value, err := wholeReference(body)
	if err != nil {
		return err
	}
	if _, err := StoreReference(ctx, tx, account, t.Name, revision, value, true); err != nil {
		return err
	}
	// A text identity is normalized, so the guard compares like with like.
	r := record{account: account, id: id, revision: revision, body: value.Body(), detail: true, linkable: true}
	err = tx.QueryRow(ctx, `SELECT id FROM `+t.Table()+` WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND detail=$4 AND deleted_at IS NULL`,
		account, id, revision, r.body).Scan(&r.row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.item, err = decodeObject(r.body, telemetry.NewCause("invalid resource detail")); err != nil {
		return err
	}
	return t.apply(ctx, tx, r)
}

// storeChangedPage retains the exact upstream list shape separately from the
// detail. In particular, the two product responses do not expose the same fields.
func (t *Table) storeChangedPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	// A list change invalidates older detail observations. On the first list, a
	// known detail can be reused unless the list has evidence of a change. The
	// rolling refresh checks changes absent from the list.
	statement := t.compiled("changed", func() string {
		return `UPDATE ` + t.Table() + ` p SET list_item=$3,list_revision=$4,
 reference_item=CASE WHEN p.detail_loaded THEN p.reference_item END,
 deleted_at=NULL,missed_scans=0,
 olist_updated_at=COALESCE($5,p.olist_updated_at),
 (detail_pending,revision)=(SELECT p.detail_pending OR refresh, CASE WHEN refresh THEN $4 ELSE p.revision END
  FROM (SELECT p.revision <= $4 AND (
   NOT p.detail_loaded OR p.deleted_at IS NOT NULL OR
   CASE WHEN p.list_item IS NULL THEN $3::jsonb->>$6 IS NOT NULL AND
    ($5::timestamptz IS NULL OR p.olist_updated_at IS NULL OR $5 > p.olist_updated_at)
   ELSE p.list_item IS DISTINCT FROM $3 END
  ) AS refresh) candidate)` + projectFields(t.typedFields, false, "p", "list_item").observedAssignments + `
 FROM (SELECT $3::jsonb r) item
 WHERE p.account_id=$1 AND p.olist_id=$2
 AND (p.deleted_at IS NULL OR p.revision < $4)
 AND replica.observation_is_current(COALESCE(p.list_revision,0),$4,p.olist_updated_at,$5)`
	})
	for i, body := range page.Items {
		var item fields
		if err := json.Unmarshal(body, &item); err != nil || item.id("id") <= 0 {
			return telemetry.NewCause("invalid contact or product list item")
		}
		id := item.id("id")
		if _, err := StoreRecord(ctx, tx, account, t.Name, revision, body, false); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, statement, account, id, body, revision, referenceUpdatedAt(item, t.UpdateFilter), t.UpdateFilter); err != nil {
			return err
		}
		if err := t.observeListed(ctx, tx, record{account: account, id: id, revision: revision, body: body}); err != nil {
			return err
		}
		if scan != 0 {
			if err := t.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	return t.mergeListPage(ctx, tx, account, page, revision, scan)
}

func referenceUpdatedAt(f fields, key string) *time.Time {
	var stamp string
	if json.Unmarshal(f[key], &stamp) == nil {
		if t, err := time.Parse(time.RFC3339, stamp); err == nil {
			return &t
		}
		if t, err := time.ParseInLocation(time.DateTime, stamp, brasilia); err == nil {
			return &t
		}
	}
	return nil
}
