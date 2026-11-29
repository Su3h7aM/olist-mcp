package replica

import (
	"context"
	"encoding/json"
	"errors"
)

func referenceListID(item []byte) (int64, error) {
	id := ReferenceID(item)
	if id <= 0 {
		return 0, errors.New("invalid reference identity")
	}
	return id, nil
}

func decodeReferencePage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, referenceListID)
}

func decodeReferenceArray(body []byte, _, offset int64) (ListPage, error) {
	var page ListPage
	if offset != 0 || json.Unmarshal(body, &page.Items) != nil || page.Items == nil {
		return page, errors.New("invalid unpaginated list")
	}
	page.Page.Total = int64(len(page.Items))
	return page, validateListIDs(page.Items, referenceListID)
}

func (r Resource) storeStandaloneReferencePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	// Keep a dedicated detail when the list has only a summary. A list can
	// revive a tombstone, but the old detail no longer proves freshness.
	statement := `INSERT INTO ` + r.Table() + ` AS r0 (account_id,olist_id,raw,list_item,revision,list_revision,name)
 SELECT $1,$2,r,r,$4,$4,COALESCE(r->>'nome',r->>'descricao',r#>>'{contato,nome}') FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
 list_item=excluded.list_item,list_revision=excluded.list_revision,
 raw=CASE WHEN NOT r0.detail_loaded OR r0.deleted_at IS NOT NULL THEN excluded.raw ELSE r0.raw END,
 name=CASE WHEN NOT r0.detail_loaded OR r0.deleted_at IS NOT NULL THEN excluded.name ELSE COALESCE(r0.name,excluded.name) END,
 detail_loaded=r0.detail_loaded AND r0.deleted_at IS NULL,
 revision=GREATEST(r0.revision,excluded.revision),synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0
 WHERE (r0.deleted_at IS NULL OR r0.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(r0.list_revision,0),excluded.list_revision,NULL,NULL)`
	for i, body := range page.Items {
		id := ReferenceID(body)
		if scan == 0 {
			if err := r.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, statement, account, id, body, revision); err != nil {
			return err
		}
		if scan != 0 {
			if err := r.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}
