package replica

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListContacts = "ListarContatosAction"
	GetContact   = "ObterContatoAction"
	ListProducts = "ListarProdutosAction"
	GetProduct   = "ObterProdutoAction"
)

func DecodeContactProductPage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeReferencePage(body, limit, offset)
}

// StoreReferencePage retains the exact upstream list shape separately from the
// detail. In particular, the two product responses do not expose the same fields.
func (r Resource) StoreReferencePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	spec, _ := ResourceByName(r.Name)
	updateField := spec.UpdateFilter
	typed := projectFields(spec.typedFields, false, "p", "list_item")
	for i, body := range page.Items {
		var item fields
		if err := json.Unmarshal(body, &item); err != nil || item.id("id") <= 0 {
			return telemetry.NewCause("invalid contact or product list item")
		}
		id := item.id("id")
		if scan == 0 {
			if err := r.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		if _, err := StoreRecord(ctx, tx, account, r.Name, revision, body, false); err != nil {
			return err
		}
		updated := referenceUpdatedAt(item, updateField)
		// A list change invalidates older detail observations. On the first
		// list, a known detail can be reused unless the list has evidence of
		// a change. The rolling refresh checks changes absent from the list.
		if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` p SET list_item=$3,list_revision=$4,
 deleted_at=NULL,missed_scans=0,
 olist_updated_at=COALESCE($5,p.olist_updated_at),
 (detail_pending,revision)=(SELECT p.detail_pending OR refresh, CASE WHEN refresh THEN $4 ELSE p.revision END
  FROM (SELECT p.revision <= $4 AND (
   NOT p.detail_loaded OR p.deleted_at IS NOT NULL OR
   CASE WHEN p.list_item IS NULL THEN $3::jsonb->>$6 IS NOT NULL AND
    ($5::timestamptz IS NULL OR p.olist_updated_at IS NULL OR $5 > p.olist_updated_at)
   ELSE p.list_item IS DISTINCT FROM $3 END
  ) AS refresh) candidate)`+typed.observedAssignments+`
 FROM (SELECT $3::jsonb r) item
 WHERE p.account_id=$1 AND p.olist_id=$2
 AND (p.deleted_at IS NULL OR p.revision < $4)
 AND replica.observation_is_current(COALESCE(p.list_revision,0),$4,p.olist_updated_at,$5)`, account, id, body, revision, updated, updateField); err != nil {
			return err
		}
		if r.Name == Contacts.Name {
			if err := storeContactTypes(ctx, tx, account, id, revision, body, true); err != nil {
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

func (r Resource) StoreReferenceDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	value, err := olistReference(body)
	if err != nil || id <= 0 || value.ID() != id {
		return telemetry.NewCause("invalid contact or product detail")
	}
	_, err = StoreReference(ctx, tx, account, r.Name, revision, value, true)
	return err
}

func StorePriceListReferences(ctx context.Context, tx Tx, account string, page ListPage, revision, _ int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	for _, item := range page.Items {
		var raw fields
		if err := json.Unmarshal(item, &raw); err != nil {
			return err
		}
		body, err := json.Marshal(fields{"id": raw["id"], "sku": raw["sku"], "descricao": raw["descricao"]})
		if err != nil {
			return err
		}
		if _, err := StoreRecord(ctx, tx, account, Products.Name, revision, body, false); err != nil {
			return err
		}
	}
	return nil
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
