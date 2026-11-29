package replica

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

const (
	ListContacts = "ListarContatosAction"
	GetContact   = "ObterContatoAction"
	ListProducts = "ListarProdutosAction"
	GetProduct   = "ObterProdutoAction"
)

func DecodeContactProductPage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		id := ReferenceID(item)
		if id <= 0 {
			return 0, errors.New("invalid contact or product identity")
		}
		return id, nil
	})
}

// StoreReferencePage retains the exact upstream list shape separately from the
// detail. In particular, the two product responses do not expose the same fields.
func (r Resource) StoreReferencePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, incremental bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	updateField := "dataAtualizacao"
	if r == Products {
		updateField = "dataAlteracao"
	}
	for i, body := range page.Items {
		var item fields
		if err := json.Unmarshal(body, &item); err != nil || item.id("id") <= 0 {
			return errors.New("invalid contact or product list item")
		}
		id := item.id("id")
		if scan == 0 {
			if err := r.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		if _, err := StoreReference(ctx, tx, account, r.Name, revision, body, false); err != nil {
			return err
		}
		updated := referenceUpdatedAt(item, updateField)
		// A list change invalidates older detail observations. On the first
		// list, a known detail can be reused unless the list has evidence of
		// a change. On incremental lists, missing timestamps cannot prove
		// that an unchanged summary still has the same detail.
		if _, err := tx.Exec(ctx, `UPDATE `+r.Table()+` p SET list_item=$3,list_revision=$4,
 deleted_at=NULL,missed_scans=0,
 olist_updated_at=COALESCE($6,p.olist_updated_at),
 (detail_pending,revision)=(SELECT p.detail_pending OR refresh, CASE WHEN refresh THEN $4 ELSE p.revision END
  FROM (SELECT p.revision <= $4 AND (
   NOT p.detail_loaded OR p.deleted_at IS NOT NULL OR
   CASE WHEN p.list_item IS NULL THEN $3::jsonb->>$7 IS NOT NULL AND
    ($6::timestamptz IS NULL OR p.olist_updated_at IS NULL OR $6 > p.olist_updated_at)
   ELSE p.list_item IS DISTINCT FROM $3 OR ($5 AND $3::jsonb->>$7 IS NULL) END
  ) AS refresh) candidate)
 WHERE p.account_id=$1 AND p.olist_id=$2
 AND (p.deleted_at IS NULL OR p.revision < $4)
 AND replica.observation_is_current(COALESCE(p.list_revision,0),$4,p.olist_updated_at,$6)`, account, id, body, revision, incremental, updated, updateField); err != nil {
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

func (r Resource) StoreReferenceDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	if id <= 0 || ReferenceID(body) != id {
		return errors.New("invalid contact or product detail")
	}
	_, err := StoreReference(ctx, tx, account, r.Name, revision, body, true)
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
		if _, err := StoreReference(ctx, tx, account, Products.Name, revision, body, false); err != nil {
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
	}
	return nil
}
