package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type invoiceItem struct {
	id      int64
	body    json.RawMessage
	product json.RawMessage
}

func invoiceObservation(body []byte) (fields, []invoiceItem, error) {
	invoice, err := decodeObject(body, telemetry.NewCause("invalid invoice"))
	if err != nil {
		return nil, nil, err
	}
	bodies, err := invoice.collection("itens")
	if err != nil {
		return nil, nil, err
	}
	var items []invoiceItem
	if bodies.Present() {
		items = make([]invoiceItem, 0, len(bodies.Rows()))
	}
	seen := make(map[int64]bool)
	for _, body := range bodies.Rows() {
		var item fields
		var id int64
		if json.Unmarshal(body, &item) != nil || item == nil {
			return nil, nil, telemetry.NewCause("invalid invoice item")
		}
		if raw := item["idItem"]; raw != nil && (json.Unmarshal(raw, &id) != nil || id < 0) {
			return nil, nil, telemetry.NewCause("invalid invoice item ID")
		}
		if id > 0 && seen[id] {
			return nil, nil, telemetry.NewCause("repeated invoice item ID")
		}
		seen[id] = id > 0
		items = append(items, invoiceItem{id, body, item["idProduto"]})
	}
	return invoice, items, nil
}

func storeInvoiceObservation(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, detail bool) error {
	parent, err := currentInvoice(ctx, tx, account, id, revision)
	if err != nil || parent == 0 {
		return err
	}
	invoice, items, err := invoiceObservation(body)
	if err != nil {
		return err
	}
	if err := storeInvoiceOrigin(ctx, tx, account, parent, id, revision, invoice["origem"]); err != nil {
		return err
	}
	var columns []string
	args := []any{account, parent}
	for _, ref := range invoiceReferences {
		if (!detail && !ref.list) || invoice[ref.key] == nil {
			continue
		}
		value, err := olistReference(invoice[ref.key])
		if err != nil {
			return err
		}
		target, err := StoreReference(ctx, tx, account, ref.Target.Name, revision, value, false)
		if err != nil {
			return err
		}
		args = append(args, target)
		columns = append(columns, fmt.Sprintf("%s=$%d", ref.Column, len(args)))
	}
	if len(columns) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE replica.invoices SET `+strings.Join(columns, ",")+` WHERE account_id=$1 AND id=$2`, args...); err != nil {
			return err
		}
	}
	if raw := invoice["marcadores"]; raw != nil && string(raw) != "null" {
		// The contract documents markers in the detail only.
		if err := storeInvoiceMarkerArray(ctx, tx, account, id, revision, raw, detailSource(detail)); err != nil {
			return err
		}
	}
	if items != nil {
		if err := storeInvoiceItems(ctx, tx, account, parent, revision, items, detail); err != nil {
			return err
		}
	}
	if detail {
		for _, child := range invoiceCollections {
			if err := child.store(ctx, tx, account, parent, revision, invoice[child.key]); err != nil {
				return err
			}
		}
		if err := invoices.storeIntegratedPayments(ctx, tx, account, id, revision, invoice); err != nil {
			return err
		}
	}
	return nil
}

func storeInvoiceItems(ctx context.Context, tx Tx, account string, parent, revision int64, items []invoiceItem, detail bool) error {
	typed := invoiceItems.typedProjection(false, "p", "raw")
	for ordinal, item := range items {
		productRef, err := olistReference(item.product)
		if err != nil {
			return err
		}
		link, err := storeCatalogueReference(ctx, tx, account, revision, productRef, "")
		if err != nil {
			return err
		}
		var id *int64
		conflict := "(invoice_id,ordinal) WHERE olist_id IS NULL"
		if item.id > 0 {
			id = &item.id
			conflict = "(account_id,olist_id)"
		}
		_, err = tx.Exec(ctx, `INSERT INTO replica.invoice_items AS p
 (account_id,invoice_id,olist_id,ordinal,raw,revision,product_id,service_id`+typed.columns+`)
 SELECT $1,$2,$3,$4,r,$6,$7,$8`+typed.values+` FROM (SELECT $5::jsonb r) item
 ON CONFLICT `+conflict+` DO UPDATE SET
 ordinal=excluded.ordinal,
 raw=CASE WHEN p.detail_loaded AND p.deleted_at IS NULL THEN p.raw ELSE excluded.raw END,
 detail_loaded=p.detail_loaded AND p.deleted_at IS NULL,
 revision=excluded.revision,synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0`+
			","+catalogueAssignment("p", "raw", "idProduto")+typed.assignments+`
 WHERE p.invoice_id=excluded.invoice_id AND replica.observation_is_current(p.revision,excluded.revision,NULL,NULL)`,
			account, parent, id, ordinal, item.body, revision, link.product, link.service)
		if err != nil {
			return err
		}
	}
	if !detail {
		return nil
	}
	return retireInvoiceChildren(ctx, tx, account, parent, revision, invoiceItems)
}

// retireInvoiceChildren deletes the rows that an invoice detail omits. The
// upserts give every row that the detail carries its revision, so no key list is
// needed.
func retireInvoiceChildren(ctx context.Context, tx Tx, account string, parent, revision int64, child Resource) error {
	return retireChildren(ctx, tx, child, "invoice_id", "id", account, parent, revision, []int64{}, authoritativeObservation, nil)
}

func storeInvoiceItemDetail(ctx context.Context, tx Tx, account string, parent, id, revision int64, body []byte) error {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") != id {
		return telemetry.NewCause("invalid invoice item detail")
	}
	productRef, err := olistReference(item["idProduto"])
	if err != nil {
		return err
	}
	link, err := storeCatalogueReference(ctx, tx, account, revision, productRef, itemType(body))
	if err != nil {
		return err
	}
	typed := invoiceItems.typedProjection(true, "p", "raw")
	_, err = tx.Exec(ctx, `UPDATE replica.invoice_items p SET raw=r,revision=$4,
 detail_loaded=true,synced_at=statement_timestamp(),product_id=CASE WHEN r ? 'idProduto' THEN $6 ELSE p.product_id END,
 service_id=CASE WHEN r ? 'idProduto' THEN $7 ELSE p.service_id END`+typed.observedAssignments+`
 FROM (SELECT $3::jsonb r) item WHERE p.account_id=$1 AND p.olist_id=$2 AND p.invoice_id=$5
 AND p.deleted_at IS NULL AND replica.observation_is_current(p.revision,$4,NULL,NULL)`, account, id, body, revision, parent, link.product, link.service)
	return err
}
