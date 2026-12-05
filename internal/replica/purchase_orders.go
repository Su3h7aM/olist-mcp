package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func storePurchaseOrderPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	typed := PurchaseOrders.typedProjection(false, "p", "list_item")
	for i, body := range page.Items {
		item, id, err := purchaseOrderFields(body)
		if err != nil {
			return err
		}
		if scan == 0 {
			if err := PurchaseOrders.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		refs, err := purchaseOrderReferences(item)
		if err != nil {
			return err
		}
		keys, err := storeReferences(ctx, tx, account, refs, revision)
		if err != nil {
			return err
		}
		args := []any{account, id, body, revision}
		columns, values, assignments, args := purchaseOrderReferenceSQL(keys, args, "p", "list_item")
		var parentID int64
		err = tx.QueryRow(ctx, `INSERT INTO `+PurchaseOrders.Table()+` AS p
 (account_id,olist_id,list_item,raw,list_revision,revision,detail_pending`+columns+typed.columns+`)
 SELECT $1,$2,$3,$3,$4,$4,true`+values+typed.values+`
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,
  raw=CASE WHEN p.detail IS NULL OR p.deleted_at IS NOT NULL THEN excluded.raw ELSE p.raw END,
  revision=GREATEST(p.revision,excluded.revision),
  detail_pending=p.detail_pending OR (p.revision < excluded.revision AND (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item))`+assignments+typed.assignments+`,
  synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0
 WHERE (p.deleted_at IS NULL OR p.revision < excluded.revision)
  AND replica.observation_is_current(COALESCE(p.list_revision,0),excluded.list_revision,NULL,NULL) RETURNING id`, args...).Scan(&parentID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := storePurchaseOrderChildren(ctx, tx, account, id, revision, item); err != nil {
			return err
		}
		if scan != 0 {
			if err := PurchaseOrders.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), page.PartitionStart, body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func storePurchaseOrderDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := purchaseOrderFields(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid purchase order detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	refs, err := purchaseOrderReferences(item)
	if err != nil {
		return err
	}
	keys, err := storeReferences(ctx, tx, account, refs, revision)
	if err != nil {
		return err
	}
	typed := PurchaseOrders.typedProjection(true, "p", "detail")
	args := []any{account, id, body, revision}
	columns, values, assignments, args := purchaseOrderReferenceSQL(keys, args, "p", "detail")
	var parentID int64
	err = tx.QueryRow(ctx, `INSERT INTO `+PurchaseOrders.Table()+` AS p
 (account_id,olist_id,detail,raw,revision`+columns+`,detail_checked_at`+typed.columns+`)
 SELECT $1,$2,$3,$3,$4`+values+`,statement_timestamp()`+typed.values+`
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  detail=excluded.detail,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,
  deleted_at=NULL,missed_scans=0,detail_pending=false,detail_checked_at=excluded.detail_checked_at,
  olist_updated_at=COALESCE(excluded.olist_updated_at,p.olist_updated_at)`+assignments+typed.assignments+`
 WHERE replica.observation_is_current(p.revision,excluded.revision,p.olist_updated_at,excluded.olist_updated_at) RETURNING id`, args...).Scan(&parentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if markers := item["marcadores"]; markers != nil && string(markers) != "null" {
		if err := StorePurchaseOrderMarkers(ctx, tx, account, id, revision, markers); err != nil {
			return err
		}
	}
	return storePurchaseOrderChildren(ctx, tx, account, id, revision, item)
}

func purchaseOrderReferenceSQL(keys map[string]*int64, args []any, alias, payload string) (string, string, string, []any) {
	var columns, values, assignments strings.Builder
	for _, field := range purchaseOrderReferenceFields {
		columns.WriteString("," + field.Column)
		args = append(args, keys[field.Column])
		fmt.Fprintf(&values, ",$%d", len(args))
		assignments.WriteString("," + referenceAssignment(alias, field.Column, payload, field.path))
	}
	return columns.String(), values.String(), assignments.String(), args
}

func storePurchaseOrderChildren(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	// Each owned collection carries its own observation (D0079): only an array
	// sets it and replaces the rows, and a null or absent field keeps both.
	if err := PurchaseOrders.storeCollection(ctx, tx, account, id, revision, revision, item, "itens", purchaseOrderItems,
		authoritativeObservation, storePurchaseOrderItemRow); err != nil {
		return err
	}
	return storePurchaseOrderInstallments(ctx, tx, account, id, revision, item)
}

// storePurchaseOrderInstallments replaces the installments that a response
// carries and records their observation. The installments have Olist IDs, so
// the shared ID-keyed store replaces them and the parent fence keeps the
// observation of the collection that observed them (D0079).
func storePurchaseOrderInstallments(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	installments, observed, err := ownedRows(item["parcelas"], false)
	if err != nil {
		return err
	}
	if !observed {
		return nil
	}
	seen := make(map[int64]bool, len(installments))
	for _, body := range installments {
		installmentID, err := purchaseOrderInstallmentID(body)
		if err != nil {
			return err
		}
		if seen[installmentID] {
			return telemetry.NewCause("duplicate purchase order installment identity")
		}
		seen[installmentID] = true
		var owner int64
		err = tx.QueryRow(ctx, `SELECT p.olist_id FROM replica.purchase_order_installments i
 JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE i.account_id=$1 AND i.olist_id=$2`, account, installmentID).Scan(&owner)
		if err == nil && owner != id {
			return telemetry.NewCause("duplicate purchase order installment identity")
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	return purchaseOrderInstallments.storeChildPage(ctx, tx, account, id, revision, revision,
		ListPage{Items: installments}, true,
		childCollection{detail: true, source: authoritativeObservation, identify: purchaseOrderInstallmentFields,
			parentCheck: "installments"})
}

func storePurchaseOrderItemRow(ctx context.Context, tx Tx, account string, parentID, ordinal, revision int64, body []byte) (bool, error) {
	spec, ok := ResourceByName(purchaseOrderItems.Name)
	if !ok {
		return false, telemetry.NewCause("unknown purchase order item resource")
	}
	column, ok := spec.ParentColumn()
	if !ok {
		return false, telemetry.NewCause("purchase order item has no parent relation")
	}
	item, err := decodeObject(body, telemetry.NewCause("invalid purchase order item"))
	if err != nil {
		return false, err
	}
	product, err := olistReference(item["produto"])
	if err != nil {
		return false, err
	}
	var productID *int64
	if product.ID() > 0 {
		productID, err = StoreReference(ctx, tx, account, Products.Name, revision, product, false)
		if err != nil {
			return false, err
		}
		if productID == nil {
			return false, telemetry.NewCause("unknown purchase order item product")
		}
	}
	typed := purchaseOrderItems.typedProjection(true, "i", "raw")
	tag, err := tx.Exec(ctx, `INSERT INTO `+purchaseOrderItems.Table()+` AS i
 (account_id,`+column+`,ordinal,raw,revision,synced_at,missed_scans,product_id`+typed.columns+`)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,$6`+typed.values+` FROM (SELECT $4::jsonb r) item
 ON CONFLICT (`+column+`,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 product_id=CASE WHEN $7 THEN excluded.product_id ELSE i.product_id END`+typed.assignments+`
 WHERE replica.observation_is_current(i.revision,excluded.revision,NULL,NULL)`,
		account, parentID, ordinal, json.RawMessage(body), revision, productID, product.Present())
	return tag.RowsAffected() == 1, err
}

func purchaseOrderInstallmentID(body []byte) (int64, error) {
	item, err := decodeObject(body, telemetry.NewCause("invalid purchase order installment identity"))
	if err != nil {
		return 0, err
	}
	identity, err := olistReference(item["id"])
	if err != nil || identity.ID() <= 0 {
		return 0, telemetry.NewCause("invalid purchase order installment identity")
	}
	return identity.ID(), nil
}

func purchaseOrderInstallmentFields(body []byte) (fields, int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item == nil {
		return nil, 0, telemetry.NewCause("invalid purchase order installment")
	}
	id, err := purchaseOrderInstallmentID(body)
	if err != nil {
		return nil, 0, err
	}
	return item, id, nil
}

func StorePurchaseOrderMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var markers []fields
	if id <= 0 || json.Unmarshal(body, &markers) != nil || markers == nil {
		return telemetry.NewCause("invalid purchase order markers")
	}
	for _, marker := range markers {
		if marker == nil || marker["descricao"] == nil {
			return telemetry.NewCause("invalid purchase order marker")
		}
		if string(marker["descricao"]) != "null" {
			var description string
			if json.Unmarshal(marker["descricao"], &description) != nil {
				return telemetry.NewCause("invalid purchase order marker")
			}
		}
	}
	return PurchaseOrders.storeMarkerArray(ctx, tx, account, id, revision, body, " AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)", authoritativeObservation)
}
