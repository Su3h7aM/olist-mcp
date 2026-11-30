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

type OrderPage = ListPage

func DecodeOrderPage(body []byte, limit, offset int64) (OrderPage, error) {
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := orderFields(item, listFields)
		return id, err
	})
}

var listFields = strings.Fields("id situacao numeroPedido ecommerce dataCriacao dataPrevista dataLimiteDespacho cliente valor vendedor transportador origemPedido")
var detailFields = strings.Fields("id numeroPedido idNotaFiscal dataFaturamento valorTotalProdutos valorTotalPedido listaPreco cliente enderecoEntrega ecommerce transportador deposito vendedor naturezaOperacao intermediador pagamento itens pagamentosIntegrados situacao data dataEntrega numeroOrdemCompra valorDesconto valorFrete valorFretePagoEmpresa valorOutrasDespesas dataPrevista dataEnvio dataLimiteDespacho observacoes observacoesInternas origemPedido notaFiscal marcadores")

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

func orderFields(body []byte, allowed []string) (fields, int64, error) {
	var f fields
	if json.Unmarshal(body, &f) != nil || f.id("id") <= 0 || len(f["numeroPedido"]) == 0 {
		return nil, 0, telemetry.NewCause("invalid order record")
	}
	for name := range f {
		if !slices.Contains(allowed, name) {
			return nil, 0, telemetry.NewCause("unknown order field")
		}
	}
	return f, f.id("id"), nil
}

type OrderTx = Tx

func lockOrders(ctx context.Context, tx Tx, account string) error {
	return lockResource(ctx, tx, account)
}

func ReserveOrderRevision(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) (int64, error) {
	return ReserveRevision(ctx, db)
}

// ConfirmOrderWrite fences observations that started before this Olist success.
// If read-back fails, the next detail read or sync still sees a pending record.
func ConfirmOrderWrite(ctx context.Context, tx OrderTx, account string, id, revision int64) error {
	if err := lockOrders(ctx, tx, account); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO replica.orders AS p (account_id, olist_id, raw, revision, write_revision, detail_pending)
 VALUES ($1,$2,'{}'::jsonb,$3,$3,true)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET write_revision=excluded.write_revision,
 detail_pending=p.detail_pending OR p.revision < excluded.write_revision,
 markers=CASE WHEN p.markers_revision >= excluded.write_revision THEN p.markers END
 WHERE p.write_revision < excluded.write_revision`, account, id, revision); err != nil {
		return err
	}
	// A sweep started before confirmation cannot publish the current order list.
	_, err := tx.Exec(ctx, "DELETE FROM replica.orders_scan WHERE account_id=$1 AND revision < $2", account, revision)
	return err
}

// StoreOrderPage saves list observations. scan is nonzero for an unfiltered
// sweep. updated is true for the incremental updates selected by Olist.
func StoreOrderPage(ctx context.Context, tx OrderTx, account string, page OrderPage, revision, scan int64, _ bool) error {
	if err := lockOrders(ctx, tx, account); err != nil {
		return err
	}
	typed := Orders.typedProjection(false, "p", "list_item")
	for i, body := range page.Items {
		f, id, err := orderFields(body, listFields)
		if err != nil {
			return err
		}
		if scan == 0 {
			if err := Orders.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		refs, err := storeReferences(ctx, tx, account, orderReferences(f, false), revision)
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
 detail_pending = p.detail_pending OR (p.revision < excluded.revision AND (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)),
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
func StoreOrderDetail(ctx context.Context, tx OrderTx, account string, upstreamID, revision int64, body []byte) error {
	f, id, err := orderFields(body, detailFields)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid order detail")
	}
	var items []json.RawMessage
	if data := f["itens"]; data != nil && json.Unmarshal(data, &items) != nil {
		return telemetry.NewCause("invalid order items")
	}
	if err := lockOrders(ctx, tx, account); err != nil {
		return err
	}
	references := orderReferences(f, true)
	refs, err := storeReferences(ctx, tx, account, references, revision)
	if err != nil {
		return err
	}
	columns, values, assignments := []string{}, []string{}, []string{}
	var markers json.RawMessage
	if validMarkers(f["marcadores"], markerKeys) {
		markers = f["marcadores"]
	}
	args := []any{account, id, body, revision, markers}
	for _, ref := range references {
		column := ref.column
		columns = append(columns, column)
		args = append(args, refs[column])
		values = append(values, fmt.Sprintf("$%d", len(args)))
		if ref.body != nil {
			assignments = append(assignments, ","+column+"=excluded."+column)
		}
	}
	typed := Orders.typedProjection(true, "p", "detail")
	var localID int64
	err = tx.QueryRow(ctx, `INSERT INTO replica.orders AS p (account_id, olist_id, detail, raw, revision, markers, markers_revision, `+strings.Join(columns, ",")+typed.columns+`,detail_checked_at)
SELECT $1,$2,$3,$3,$4,$5,$4,`+strings.Join(values, ",")+typed.values+`,statement_timestamp() FROM (SELECT $3::jsonb r) s
ON CONFLICT (account_id,olist_id) DO UPDATE SET detail=excluded.detail, raw=excluded.raw, revision=excluded.revision,
 synced_at=excluded.synced_at, deleted_at=NULL, missed_scans=0, detail_pending=false,
 markers=CASE WHEN p.markers_revision > excluded.revision THEN p.markers ELSE excluded.markers END,
 markers_revision=GREATEST(p.markers_revision,excluded.markers_revision)`+strings.Join(assignments, "")+typed.assignments+`,detail_checked_at=excluded.detail_checked_at
WHERE p.write_revision <= excluded.revision AND COALESCE(p.list_revision,0) <= excluded.revision
 AND (replica.observation_is_current(p.revision, excluded.revision, p.olist_updated_at, excluded.olist_updated_at)
 OR (p.detail IS NULL AND p.deleted_at IS NULL AND excluded.revision = p.revision))
RETURNING id`, args...).Scan(&localID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM replica.order_items WHERE order_id=$1", localID); err != nil {
		return err
	}
	for ordinal, item := range items {
		var row fields
		if json.Unmarshal(item, &row) != nil || row == nil {
			return telemetry.NewCause("invalid order item")
		}
		product, err := StoreReference(ctx, tx, account, Products.Name, revision, row["produto"], false)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO replica.order_items (account_id,order_id,product_id,ordinal,raw,revision,quantity,unit_price)
 VALUES ($1,$2,$3,$4,$5,$6,($5::jsonb->>'quantidade')::numeric,($5::jsonb->>'valorUnitario')::numeric)`,
			account, localID, product, ordinal, item, revision); err != nil {
			return err
		}
	}
	if err := storeOrderInstallments(ctx, tx, account, id, revision, f); err != nil {
		return err
	}
	return nil
}

// markerKeys are the properties of a documented marker item of an order and of a
// financial account.
var markerKeys = []string{"descricao"}

// validMarkers reports whether body is a marker array whose items carry only the
// documented properties.
func validMarkers(body []byte, keys []string) bool {
	var markers []fields
	if json.Unmarshal(body, &markers) != nil || markers == nil {
		return false
	}
	return !slices.ContainsFunc(markers, func(f fields) bool {
		if f == nil || f["descricao"] == nil {
			return true
		}
		for name := range f {
			if !slices.Contains(keys, name) {
				return true
			}
		}
		return false
	})
}

// StoreMarkers stores the independent order markers response, which has its own revision.
func StoreMarkers(ctx context.Context, tx OrderTx, account string, id, revision int64, body []byte) error {
	return Orders.storeMarkers(ctx, tx, account, id, revision, body, " AND p.write_revision <= excluded.markers_revision", markerKeys)
}
