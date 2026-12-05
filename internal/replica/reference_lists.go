package replica

import (
	"context"
	"strconv"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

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
