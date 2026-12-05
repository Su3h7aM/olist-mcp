package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListOrders      = "ListarPedidosAction"
	GetOrder        = "ObterPedidoAction"
	GetOrderMarkers = "ObterMarcadoresPedidoAction"
)

func DecodeOrderPage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := orderFields(item)
		return id, err
	})
}

type fields map[string]json.RawMessage

func (f fields) id(name string) int64 {
	var id int64
	if json.Unmarshal(f[name], &id) != nil {
		return 0
	}
	return id
}

func (f fields) nested(name string) fields {
	var value fields
	_ = json.Unmarshal(f[name], &value)
	return value
}

// orderFields reads one order record. It checks the identity and the order
// number, not the key set: raw keeps a key that the contract does not list
// (0109 rule 1).
func orderFields(body []byte) (fields, int64, error) {
	f, id, err := decodeIdentified(body, telemetry.NewCause("invalid order record"))
	if err != nil {
		return nil, 0, err
	}
	if len(f["numeroPedido"]) == 0 {
		return nil, 0, telemetry.NewCause("invalid order record")
	}
	return f, id, nil
}

// keepOrderItemObservation preserves the proof only while the parent observation
// it describes is still current.
func keepOrderItemObservation(condition string) string {
	return ",items_checked_at=CASE WHEN " + condition + " THEN p.items_checked_at END" +
		",items_revision=CASE WHEN " + condition + " THEN p.items_revision END"
}

// ConfirmOrderWrite fences observations that started before this Olist success.
// If read-back fails, the next detail read or sync still sees a pending record.
func ConfirmOrderWrite(ctx context.Context, tx Tx, account string, id, revision int64) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO replica.orders AS p (account_id, olist_id, raw, revision, write_revision, detail_pending)
 VALUES ($1,$2,'{}'::jsonb,$3,$3,true)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET write_revision=excluded.write_revision,
 detail_pending=p.detail_pending OR p.revision < excluded.write_revision,
 markers=CASE WHEN p.markers_revision >= excluded.write_revision THEN p.markers END`+
		keepOrderItemObservation("p.items_revision >= excluded.write_revision")+`
 WHERE p.write_revision < excluded.write_revision`, account, id, revision); err != nil {
		return err
	}
	// A sweep started before confirmation cannot publish the current order list.
	_, err := tx.Exec(ctx, "DELETE FROM replica.orders_scan WHERE account_id=$1 AND revision < $2", account, revision)
	return err
}

// StoreOrderPage saves list observations. scan is nonzero for an unfiltered
// sweep. updated is true for the incremental updates selected by Olist.
func StoreOrderPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	typed := Orders.typedProjection(false, "p", "list_item")
	const changed = "p.revision < excluded.revision AND (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)"
	keepItems := keepOrderItemObservation("NOT (" + changed + ")")
	for i, body := range page.Items {
		f, id, err := orderFields(body)
		if err != nil {
			return err
		}
		if scan == 0 {
			if err := Orders.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		references, err := orderReferences(f, false)
		if err != nil {
			return err
		}
		refs, err := storeReferences(ctx, tx, account, references, revision)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO replica.orders AS p (account_id, olist_id, list_item, raw, revision, list_revision, detail_pending,
 customer_id, carrier_id, seller_id, ecommerce_id`+typed.columns+`)
SELECT $1, $2, $3, $3, $4, $4, true, $5, $6, $7, $8`+typed.values+` FROM (SELECT $3::jsonb r) s
ON CONFLICT (account_id, olist_id) DO UPDATE SET
 list_item = excluded.list_item, list_revision = excluded.list_revision`+typed.assignments+`,
 `+referenceAssignment("p", "customer_id", "list_item", "cliente")+`,
 `+referenceAssignment("p", "carrier_id", "list_item", "transportador")+`,
 `+referenceAssignment("p", "seller_id", "list_item", "vendedor")+`,
 `+referenceAssignment("p", "ecommerce_id", "list_item", "ecommerce")+`,
 detail_pending = p.detail_pending OR (`+changed+`)`+keepItems+`,
 raw = CASE WHEN p.detail IS NULL THEN excluded.raw ELSE p.raw END,
 revision = CASE WHEN p.detail IS NULL THEN excluded.revision ELSE p.revision END,
 synced_at = excluded.synced_at, deleted_at = NULL, missed_scans=0
WHERE p.write_revision <= excluded.revision AND (p.deleted_at IS NULL OR p.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(p.list_revision, 0), excluded.list_revision, NULL, NULL)`,
			account, id, body, revision, refs["customer_id"], refs["carrier_id"], refs["seller_id"], refs["ecommerce_id"]); err != nil {
			return err
		}
		if scan != 0 {
			if err := Orders.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), page.PartitionStart, body, " AND write_revision <= $3"); err != nil {
				return err
			}
		}
	}
	return nil
}

// StoreOrderDetail saves the detail and replaces its items in the same transaction.
func StoreOrderDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	f, id, err := orderFields(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid order detail")
	}
	items, err := f.collection("itens")
	if err != nil {
		return err
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	references, err := orderReferences(f, true)
	if err != nil {
		return err
	}
	refs, err := storeReferences(ctx, tx, account, references, revision)
	if err != nil {
		return err
	}
	columns, values, assignments := []string{}, []string{}, []string{}
	// A detail that carries no marker array is no marker observation, so it keeps
	// the stored markers. An empty array is an observation that clears them.
	var markers json.RawMessage
	markersObserved := validMarkers(f["marcadores"])
	if markersObserved {
		markers = f["marcadores"]
	}
	args := []any{account, id, body, revision, markers}
	for _, ref := range references {
		column := ref.column
		columns = append(columns, column)
		args = append(args, refs[column])
		values = append(values, fmt.Sprintf("$%d", len(args)))
		if ref.value.Present() {
			assignments = append(assignments, ","+column+"=excluded."+column)
		}
	}
	args = append(args, markersObserved)
	markersParam := len(args)
	typed := Orders.typedProjection(true, "p", "detail")
	var localID int64
	// A newer marker observation keeps its markers, so the typed rows follow the
	// column only when this detail wrote it.
	var markersApplied bool
	err = tx.QueryRow(ctx, `INSERT INTO replica.orders AS p (account_id, olist_id, detail, raw, revision, markers, markers_revision, `+strings.Join(columns, ",")+typed.columns+`,detail_checked_at)
SELECT $1,$2,$3,$3,$4,$5,CASE WHEN $`+strconv.Itoa(markersParam)+` THEN $4::bigint END,`+strings.Join(values, ",")+typed.values+`,statement_timestamp() FROM (SELECT $3::jsonb r) s
ON CONFLICT (account_id,olist_id) DO UPDATE SET detail=excluded.detail, raw=excluded.raw, revision=excluded.revision,
 synced_at=excluded.synced_at, deleted_at=NULL, missed_scans=0, detail_pending=false, items_pending=false,
 markers=CASE WHEN p.markers_revision > excluded.revision THEN p.markers
  WHEN $`+strconv.Itoa(markersParam)+` THEN excluded.markers ELSE p.markers END,
 markers_revision=CASE WHEN $`+strconv.Itoa(markersParam)+` THEN GREATEST(p.markers_revision,excluded.markers_revision) ELSE p.markers_revision END`+
		keepOrderItemObservation("p.deleted_at IS NULL AND (p.detail - 'itens') = (excluded.detail - 'itens')")+
		strings.Join(assignments, "")+typed.assignments+`,detail_checked_at=excluded.detail_checked_at
WHERE p.write_revision <= excluded.revision AND COALESCE(p.list_revision,0) <= excluded.revision
 AND (replica.observation_is_current(p.revision, excluded.revision, p.olist_updated_at, excluded.olist_updated_at)
 OR (p.detail IS NULL AND p.deleted_at IS NULL AND excluded.revision = p.revision))
RETURNING id, p.markers_revision IS NOT DISTINCT FROM $4`, args...).Scan(&localID, &markersApplied)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if markersObserved && markersApplied {
		if err := Orders.storeMarkerRows(ctx, tx, account, id, revision, revision, markers, authoritativeObservation); err != nil {
			return err
		}
	}
	// Only an array replaces the rows and records a new items observation.
	if items.Present() {
		for ordinal, item := range items.Rows() {
			var row fields
			if json.Unmarshal(item, &row) != nil || row == nil {
				return telemetry.NewCause("invalid order item")
			}
			productRef, err := olistReference(row["produto"])
			if err != nil {
				return err
			}
			product, err := StoreReference(ctx, tx, account, Products.Name, revision, productRef, false)
			if err != nil {
				return err
			}
			// An item that omits the product keeps the stored one; a present 0
			// clears it.
			if _, err := tx.Exec(ctx, `INSERT INTO replica.order_items AS oi (account_id,order_id,product_id,ordinal,raw,revision`+orderItemProjection.columns+`)
 SELECT $1,$2,CASE WHEN $7 THEN $3::bigint END,$4,$5,$6`+orderItemProjection.values+` FROM (SELECT $5::jsonb r) item
 ON CONFLICT (order_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 product_id=CASE WHEN $7 THEN excluded.product_id ELSE oi.product_id END,
 quantity=excluded.quantity,unit_price=excluded.unit_price
 WHERE replica.observation_is_current(oi.revision,excluded.revision,NULL,NULL)`,
				account, localID, product, ordinal, item, revision, productRef.Present()); err != nil {
				return err
			}
		}
		// An item that the collection no longer carries is gone.
		if _, err := tx.Exec(ctx, `DELETE FROM replica.order_items WHERE order_id=$1 AND ordinal >= $2`,
			localID, len(items.Rows())); err != nil {
			return err
		}
		if err := markCollectionObserved(ctx, tx, Orders, account, id, orderItemCollection, revision); err != nil {
			return err
		}
	}
	if err := storeOrderInstallments(ctx, tx, account, id, revision, f); err != nil {
		return err
	}
	return Orders.storeIntegratedPayments(ctx, tx, account, id, revision, f)
}

// orderItemFields are the numeric columns of an order item. They pass the
// shared numeric cast like every other number (0109 rule 3).
var orderItemFields = []typedField{
	{column: "quantity", cast: "numeric", detailPath: "quantidade"},
	{column: "unit_price", cast: "numeric", detailPath: "valorUnitario", money: true},
}

var orderItemProjection = projectInsert(orderItemFields)

// validMarkers reports whether body is a marker array whose items carry the
// documented description. A key that the contract does not list stays in raw
// (0109 rule 1). A null body is no observation: it must not replace the markers
// that the replica holds.
func validMarkers(body []byte) bool {
	var markers []fields
	if json.Unmarshal(body, &markers) != nil || markers == nil {
		return false
	}
	return !slices.ContainsFunc(markers, func(f fields) bool {
		return f == nil || f["descricao"] == nil
	})
}

// StoreMarkers stores the independent order markers response, which has its own revision.
func StoreMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return Orders.storeMarkers(ctx, tx, account, id, revision, body, " AND p.write_revision <= excluded.markers_revision")
}
