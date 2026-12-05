package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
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
// number, not the key set: the stored JSON keeps a key that the contract does not list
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
	_, err := tx.Exec(ctx, `INSERT INTO replica.orders AS p (account_id, olist_id, revision, write_revision, detail_pending)
 VALUES ($1,$2,$3,$3,true)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET write_revision=excluded.write_revision,
 detail_pending=p.detail_pending OR p.revision < excluded.write_revision,
 markers_present=CASE WHEN p.markers_revision >= excluded.write_revision THEN p.markers_present ELSE false END`+
		keepOrderItemObservation("p.items_revision >= excluded.write_revision")+`
 WHERE p.write_revision < excluded.write_revision`, account, id, revision)
	if err != nil {
		return err
	}
	return Orders.ConfirmListWrite(ctx, tx, account, id, revision)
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
		references, err := orderReferences(f, false)
		if err != nil {
			return err
		}
		refs, err := storeReferences(ctx, tx, account, references, revision)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO replica.orders AS p (account_id, olist_id, list_item, revision, list_revision, detail_pending,
 contact_id, carrier_contact_id, seller_id, ecommerce_channel_id`+typed.columns+`)
SELECT $1, $2, $3, $4, $4, true, $5, $6, $7, $8`+typed.values+` FROM (SELECT $3::jsonb r) s
ON CONFLICT (account_id, olist_id) DO UPDATE SET
 list_item = excluded.list_item, list_revision = excluded.list_revision`+typed.assignments+`,
 `+referenceAssignment("p", "contact_id", "list_item", "cliente")+`,
 `+referenceAssignment("p", "carrier_contact_id", "list_item", "transportador")+`,
 `+referenceAssignment("p", "seller_id", "list_item", "vendedor")+`,
 `+referenceAssignment("p", "ecommerce_channel_id", "list_item", "ecommerce")+`,
 detail_pending = p.detail_pending OR (`+changed+`)`+keepItems+`,
 reference_item = CASE WHEN p.detail IS NULL THEN NULL ELSE p.reference_item END,
 revision = CASE WHEN p.detail IS NULL THEN excluded.revision ELSE p.revision END,
 synced_at = excluded.synced_at, deleted_at = NULL, missed_scans=0
WHERE p.write_revision <= excluded.revision AND (p.deleted_at IS NULL OR p.revision < excluded.revision)
 AND replica.observation_is_current(COALESCE(p.list_revision, 0), excluded.list_revision, NULL, NULL)`,
			account, id, body, revision, refs["contact_id"], refs["carrier_contact_id"], refs["seller_id"], refs["ecommerce_channel_id"]); err != nil {
			return err
		}
		if scan != 0 {
			if err := Orders.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i)); err != nil {
				return err
			}
		}
	}
	return Orders.mergeListPage(ctx, tx, account, page, revision, scan)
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
	markers := f["marcadores"]
	markersObserved := validMarkers(markers)
	args := []any{account, id, body, revision, markersObserved}
	for _, ref := range references {
		column := ref.column
		columns = append(columns, column)
		args = append(args, refs[column])
		values = append(values, fmt.Sprintf("$%d", len(args)))
		if ref.value.Present() {
			assignments = append(assignments, ","+column+"=excluded."+column)
		}
	}
	typed := Orders.typedProjection(true, "p", "detail")
	var localID int64
	// A newer marker observation keeps its markers, so the typed rows follow the
	// column only when this detail wrote it.
	var markersApplied bool
	err = tx.QueryRow(ctx, `INSERT INTO replica.orders AS p (account_id, olist_id, detail, revision, markers_present, markers_revision, `+strings.Join(columns, ",")+typed.columns+`,detail_checked_at)
SELECT $1,$2,$3,$4,$5,CASE WHEN $5 THEN $4::bigint END,`+strings.Join(values, ",")+typed.values+`,statement_timestamp() FROM (SELECT $3::jsonb r) s
ON CONFLICT (account_id,olist_id) DO UPDATE SET detail=excluded.detail, reference_item=NULL, revision=excluded.revision,
 synced_at=excluded.synced_at, deleted_at=NULL, missed_scans=0, detail_pending=false, items_pending=false,
 markers_present=p.markers_present OR (excluded.markers_present AND COALESCE(p.markers_revision,0) <= excluded.revision),
 markers_revision=GREATEST(p.markers_revision,excluded.markers_revision)`+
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
			link, err := storeCatalogueReference(ctx, tx, account, revision, productRef, itemType(productRef.Body()))
			if err != nil {
				return err
			}
			// An item that omits the product keeps the stored one; a present 0
			// clears it.
			if _, err := tx.Exec(ctx, `INSERT INTO replica.order_items AS oi (account_id,order_id,product_id,ordinal,raw,revision,service_id`+orderItemProjection.columns+`)
 SELECT $1,$2,CASE WHEN $7 THEN $3::bigint END,$4,$5,$6,CASE WHEN $7 THEN $8::bigint END`+orderItemProjection.values+` FROM (SELECT $5::jsonb r) item
 ON CONFLICT (order_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 `+catalogueObserved("oi", "$7")+`,
 quantity=excluded.quantity,unit_price_amount=excluded.unit_price_amount
 WHERE replica.observation_is_current(oi.revision,excluded.revision,NULL,NULL)`,
				account, localID, link.product, ordinal, item, revision, productRef.Present(), link.service); err != nil {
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
	{column: "unit_price_amount", cast: "numeric", detailPath: "valorUnitario", money: true},
}

var orderItemProjection = projectInsert(orderItemFields)

// validMarkers reports whether body is a marker array whose items carry the
// documented description. A key that the contract does not list stays in the JSON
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
