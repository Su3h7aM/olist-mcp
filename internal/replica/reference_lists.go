package replica

import (
	"context"
	"slices"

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

type referenceObservation func(context.Context, Tx, string, int64, int64, []byte) error

// requiredLink is a NOT NULL link column of a listed row. The first insert of
// the row must carry it, so it cannot wait for a referenceObservation.
type requiredLink struct {
	column string
	// resolve returns the local key of the target and creates its reference row
	// when the target is not replicated yet.
	resolve func(ctx context.Context, tx Tx, account string, revision int64, body []byte) (int64, error)
}

func (r Resource) storeReferenceSweep(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64,
	identify func([]byte) (int64, error), observe referenceObservation) error {
	return r.storeLinkedReferenceSweep(ctx, tx, account, page, revision, scan, identify, nil, observe)
}

func (r Resource) storeLinkedReferenceSweep(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64,
	identify func([]byte) (int64, error), link *requiredLink, observe referenceObservation) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	// Keep a dedicated detail when the list has only a summary. A list can
	// revive a tombstone, but the old detail no longer proves freshness.
	columns, values, detail := "", "", ""
	spec, _ := ResourceByName(r.Name)
	if spec.Detail.Store != nil {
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
	}
	// The page fills the name from the payload itself, so a typed name field stays
	// out of the projection; every other typed field follows this observation.
	fields := slices.DeleteFunc(slices.Clone(spec.typedFields), func(field typedField) bool { return field.column == "name" })
	typed := projectFields(fields, false, "r0", "list_item")
	linkColumn, linkValue, linkUpdate := "", "", ""
	if link != nil {
		linkColumn, linkValue = ","+link.column, ",$5"
		// A newer observation of the row keeps its link.
		linkUpdate = "," + link.column + "=CASE WHEN r0.revision > excluded.revision THEN r0." + link.column +
			" ELSE excluded." + link.column + " END"
	}
	statement := `INSERT INTO ` + r.Table() + ` AS r0 (account_id,olist_id,raw,list_item,revision,list_revision,name` + columns + typed.columns + linkColumn + `)
 SELECT $1,$2,r,r,$4,$4,COALESCE(r->>'nome',r->>'descricao',r#>>'{contato,nome}')` + values + typed.values + linkValue + ` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 list_item=excluded.list_item,list_revision=excluded.list_revision,
 raw=CASE WHEN NOT r0.detail_loaded OR r0.deleted_at IS NOT NULL THEN excluded.raw ELSE r0.raw END,
 name=CASE WHEN NOT r0.detail_loaded OR r0.deleted_at IS NOT NULL THEN excluded.name ELSE COALESCE(r0.name,excluded.name) END,
 detail_loaded=r0.detail_loaded AND r0.deleted_at IS NULL,
 revision=GREATEST(r0.revision,excluded.revision),synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + detail + selectedAssignments(fields, "r0") + linkUpdate + `
 WHERE (r0.deleted_at IS NULL OR r0.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(r0.list_revision,0),excluded.list_revision,NULL,NULL)`
	for i, body := range page.Items {
		id, err := identify(body)
		if err != nil {
			return err
		}
		if scan == 0 {
			if err := r.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		args := []any{account, id, body, revision}
		if link != nil {
			target, err := link.resolve(ctx, tx, account, revision, body)
			if err != nil {
				return err
			}
			args = append(args, target)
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
			if err := r.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), page.PartitionStart, body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}
