package replica

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Parity group N, picking part: one list and one detail that carries the items.
const (
	ListPickingOrders = "ListarSeparacaoAction"
	GetPickingOrder   = "ObterSeparacaoAction"

	pickingListStatusScope    = schemaProperties + "ListagemSeparacaoResponseModel/properties/situacao"
	pickingDetailStatusScope  = schemaProperties + "ObterSeparacaoResponseModel/properties/situacao"
	pickingCheckoutScope      = schemaProperties + "ObterSeparacaoResponseModel/properties/situacaoCheckout"
	pickingOrderStatusScope   = schemaProperties + "SeparacaoVendaResponseModel/properties/situacao"
	pickingInvoiceStatusScope = schemaProperties + "SeparacaoNotaResponseModel/properties/situacao"
)

var (
	PickingOrders     = Resource{Name: "picking_orders", Label: "Picking orders", Interval: 15 * time.Minute}
	pickingOrderItems = Resource{Name: "picking_order_items"}
)

// A picking reference is a nested object, except the packer user ID. The scalar
// form goes through the same helper as the invoice keys.
type pickingReference struct {
	column, path string
	target       Resource
	scalar       bool
}

var pickingReferences = []pickingReference{
	{"contact_id", "cliente", Contacts, false},
	{"order_id", "venda", Orders, false},
	{"invoice_id", "notaFiscal", invoices, false},
	{"shipping_method_id", "formaEnvio", shippingMethods, false},
	{"ecommerce_channel_id", "ecommerce", ecommerce, false},
}

var pickingDetailReferences = append(slices.Clone(pickingReferences),
	pickingReference{"user_id", "idUsuarioEmbalador", users, true})

// The list response carries a summary of the sale, the invoice and the sales
// channel. Those recorded values stay typed on the picking order as well as on
// the referenced row, because the picking answer must not depend on the other
// sync having run first.
var pickingOrderTypedFields = []typedField{
	enumSlug(typedField{column: "status", detailPath: "situacao", enum: pickingDetailStatusScope, listEnum: pickingListStatusScope}),
	enumSlug(typedField{column: "checkout_status", detailPath: "situacaoCheckout", detailOnly: true, enum: pickingCheckoutScope}),
	{column: "freight_method", detailPath: "formaFrete", detailOnly: true},
	{column: "source_object", detailPath: "objOrigem", detailOnly: true},
	{column: "source_status", cast: "bigint", detailPath: "situacaoOrigem", detailOnly: true},
	{column: "volumes", detailPath: "volumes", detailOnly: true},
	{column: "created_at", detailPath: "dataCriacao", transform: invoiceTimestamp},
	{column: "separated_at", detailPath: "dataSeparacao", transform: invoiceTimestamp},
	{column: "checkout_at", detailPath: "dataCheckout", transform: invoiceTimestamp},
	{column: "issue_date", cast: "date", detailPath: "dataEmissao", listOnly: true},
	{column: "linked_source_id", cast: "bigint", detailPath: "idOrigemVinc", listOnly: true},
	{column: "linked_source_object", detailPath: "objOrigemVinc", listOnly: true},
	{column: "order_number", cast: "bigint", detailPath: "venda,numero"},
	{column: "order_date", cast: "date", detailPath: "venda,data"},
	enumSlug(typedField{column: "order_status", detailPath: "venda,situacao", enum: pickingOrderStatusScope}),
	{column: "invoice_number", cast: "bigint", detailPath: "notaFiscal,numero"},
	{column: "invoice_issue_date", cast: "date", detailPath: "notaFiscal,dataEmissao"},
	enumSlug(typedField{column: "invoice_status", detailPath: "notaFiscal,situacao", enum: pickingInvoiceStatusScope}),
	{column: "ecommerce_name", detailPath: "ecommerce,nome"},
	{column: "ecommerce_order_number", detailPath: "ecommerce,numeroPedidoEcommerce"},
	{column: "sales_channel_order_number", detailPath: "ecommerce,numeroPedidoCanalVenda"},
	{column: "sales_channel", detailPath: "ecommerce,canalVenda"},
	{column: "shipping_method_name", detailPath: "formaEnvio,nome"},
}

var pickingItemTypedFields = []typedField{
	{column: "quantity", cast: "numeric", detailPath: "quantidade"},
	{column: "unit", detailPath: "unidade"},
	{column: "location", detailPath: "localizacao"},
	{column: "additional_info", detailPath: "infoAdicional"},
}

func parityGroupP() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: PickingOrders, typedFields: pickingOrderTypedFields,
			ListOperation: ListPickingOrders, DecodePage: DecodePickingOrderPage, StorePage: storePickingOrderPage,
			Detail: DetailPolicy{
				Operation: GetPickingOrder, PendingPredicate: detailPending,
				PendingDate: createdAt,
				Store:       storePickingOrderDetail,
				Refresh:     standardDetailRefresh,
			},
			Relations: []ResourceRelation{
				{"contact_id", Contacts}, {"order_id", Orders}, {"invoice_id", invoices},
				{"shipping_method_id", shippingMethods}, {"ecommerce_channel_id", ecommerce},
				{"user_id", users},
			},
		},
		{
			Resource: pickingOrderItems, Parent: PickingOrders, typedFields: pickingItemTypedFields,
			// The parent relation comes first: ParentColumn names it (D0073).
			Relations: []ResourceRelation{{"picking_order_id", PickingOrders}, {"product_id", Products}},
		},
	}
}

// pickingOrderFields accepts keys that the contract does not document: raw
// keeps them and the sync must not refuse the record.
func pickingOrderFields(body []byte) (fields, int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid picking order identity")
	}
	return item, item.id("id"), nil
}

func DecodePickingOrderPage(body []byte, limit, offset int64) (ListPage, error) {
	reduced, err := pickingOrderListEnvelope(body)
	if err != nil {
		return ListPage{}, err
	}
	return decodeResourcePage(reduced, limit, offset, func(item []byte) (int64, error) {
		_, id, err := pickingOrderFields(item)
		return id, err
	})
}

// pickingOrderListEnvelope drops keys that the contract does not document. The
// shared page decoder keeps the pagination and count checks.
func pickingOrderListEnvelope(body []byte) ([]byte, error) {
	var shape map[string]json.RawMessage
	if json.Unmarshal(body, &shape) != nil || shape == nil {
		return nil, telemetry.NewCause("expected a paginated list object")
	}
	if shape["itens"] == nil || shape["paginacao"] == nil {
		return nil, telemetry.NewCause("expected itens and paginacao in the list object")
	}
	return json.Marshal(map[string]json.RawMessage{"itens": shape["itens"], "paginacao": shape["paginacao"]})
}

// pickingReferenceBody reads one nested reference. A negative ID is invalid.
// An absent value, null and 0 are unset (0097). A scalar ID is accepted as a
// number or as text.
func pickingReferenceBody(raw json.RawMessage, scalar bool) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if scalar {
		id, err := pickingReferenceID(raw)
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, nil
		}
		return json.RawMessage(fmt.Sprintf(`{"id":%d}`, id)), nil
	}
	var ref fields
	if json.Unmarshal(raw, &ref) == nil && ref != nil {
		idRaw, ok := ref["id"]
		if !ok {
			return nil, telemetry.NewCause("invalid picking reference")
		}
		id, err := pickingReferenceID(idRaw)
		if err != nil {
			return nil, err
		}
		if id == 0 {
			return nil, nil
		}
		return raw, nil
	}
	// A bare number or numeric text is a reference ID too. Bare 0 and "0" are
	// unset; a negative or unparseable value is an error.
	id, err := pickingReferenceID(raw)
	if err != nil {
		return nil, err
	}
	if id == 0 {
		return nil, nil
	}
	return json.RawMessage(fmt.Sprintf(`{"id":%d}`, id)), nil
}

// pickingReferenceID reads an Olist reference ID, as a number or as numeric
// text. An absent or null value is 0. A negative or unparseable value is an
// error.
func pickingReferenceID(raw json.RawMessage) (int64, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, nil
	}
	var id int64
	if json.Unmarshal(raw, &id) == nil {
		if id < 0 {
			return 0, telemetry.NewCause("negative picking reference")
		}
		return id, nil
	}
	var text string
	if json.Unmarshal(raw, &text) != nil {
		return 0, telemetry.NewCause("invalid picking reference")
	}
	parsed, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, telemetry.NewCause("invalid picking reference")
	}
	if parsed < 0 {
		return 0, telemetry.NewCause("negative picking reference")
	}
	return parsed, nil
}

// storePickingReference keeps the key of a reference row. A target with its own
// typed rows (the order) is linked only when the replica already holds it: a
// placeholder would not carry the typed columns that D0067 requires.
func storePickingReference(ctx context.Context, tx Tx, account, resource string, revision int64, body []byte) (*int64, error) {
	spec, ok := ResourceByName(resource)
	if !ok {
		return nil, telemetry.NewCause("unknown picking reference resource")
	}
	if spec.Reference {
		return StoreReference(ctx, tx, account, resource, revision, body, false)
	}
	id := ReferenceID(body)
	if id <= 0 {
		return nil, nil
	}
	var key int64
	err := tx.QueryRow(ctx, "SELECT id FROM "+spec.Table()+" WHERE account_id=$1 AND olist_id=$2", account, id).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &key, nil
}

func storePickingReferences(ctx context.Context, tx Tx, account string, refs []pickingReference, revision int64, item fields) (map[string]*int64, error) {
	keys := make(map[string]*int64, len(refs))
	for _, ref := range refs {
		body, err := pickingReferenceBody(item[ref.path], ref.scalar)
		if err != nil {
			return nil, err
		}
		key, err := storePickingReference(ctx, tx, account, ref.target.Name, revision, body)
		if err != nil {
			return nil, err
		}
		keys[ref.column] = key
	}
	return keys, nil
}

func storePickingOrderPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	typed := PickingOrders.typedProjection(false, "p", "list_item")
	columns, values, assignments := "", "", ""
	next := 5
	for _, ref := range pickingReferences {
		columns += "," + ref.column
		values += fmt.Sprintf(",$%d", next)
		next++
		assignments += "," + referenceAssignment("p", ref.column, "list_item", ref.path)
	}
	statement := `INSERT INTO ` + PickingOrders.Table() + ` AS p
 (account_id,olist_id,list_item,raw,list_revision,revision,detail_pending` + columns + typed.columns + `)
 SELECT $1,$2,$3,$3,$4::bigint,$4::bigint,true` + values + typed.values + `
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,
  raw=CASE WHEN p.detail IS NULL OR p.deleted_at IS NOT NULL THEN excluded.raw ELSE p.raw END,
  revision=GREATEST(p.revision,excluded.revision),
  detail_pending=p.detail_pending OR (p.revision < excluded.revision AND (p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)),
  synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0` + assignments + typed.assignments + `
 WHERE (p.deleted_at IS NULL OR p.revision < excluded.revision)
  AND replica.observation_is_current(COALESCE(p.list_revision,0),excluded.list_revision,NULL,NULL)`
	for i, body := range page.Items {
		item, id, err := pickingOrderFields(body)
		if err != nil {
			return err
		}
		if scan == 0 {
			if err := PickingOrders.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		keys, err := storePickingReferences(ctx, tx, account, pickingReferences, revision, item)
		if err != nil {
			return err
		}
		args := []any{account, id, body, revision}
		for _, ref := range pickingReferences {
			args = append(args, keys[ref.column])
		}
		if _, err := tx.Exec(ctx, statement, args...); err != nil {
			return err
		}
		if scan != 0 {
			if err := PickingOrders.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), page.PartitionStart, body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func storePickingOrderDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := pickingOrderFields(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid picking order detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	keys, err := storePickingReferences(ctx, tx, account, pickingDetailReferences, revision, item)
	if err != nil {
		return err
	}
	typed := PickingOrders.typedProjection(true, "p", "detail")
	columns := make([]string, 0, len(pickingDetailReferences))
	values := make([]string, 0, len(pickingDetailReferences))
	assignments := make([]string, 0, len(pickingDetailReferences))
	args := []any{account, id, body, revision}
	for _, ref := range pickingDetailReferences {
		columns = append(columns, ref.column)
		args = append(args, keys[ref.column])
		values = append(values, fmt.Sprintf("$%d", len(args)))
		assignments = append(assignments, ","+referenceAssignment("p", ref.column, "detail", ref.path))
	}
	_, err = tx.Exec(ctx, `INSERT INTO `+PickingOrders.Table()+` AS p
 (account_id,olist_id,detail,raw,revision,`+strings.Join(columns, ",")+`,detail_checked_at`+typed.columns+`)
 SELECT $1,$2,$3,$3,$4,`+strings.Join(values, ",")+`,statement_timestamp()`+typed.values+`
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  detail=excluded.detail,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,
  deleted_at=NULL,missed_scans=0,detail_pending=false,detail_checked_at=excluded.detail_checked_at,
  olist_updated_at=COALESCE(excluded.olist_updated_at,p.olist_updated_at)`+strings.Join(assignments, "")+typed.assignments+`
 WHERE replica.observation_is_current(p.revision,excluded.revision,p.olist_updated_at,excluded.olist_updated_at)`, args...)
	if err != nil {
		return err
	}
	rows, err := childItems(item, "itens")
	if err != nil || rows == nil {
		return err
	}
	return pickingOrderItems.replaceChildLinks(ctx, tx, account, id, revision, revision, rows, storePickingOrderItem)
}

func storePickingOrderItem(ctx context.Context, tx Tx, account string, pickingOrderID, ordinal, revision int64, body []byte) error {
	var item fields
	if json.Unmarshal(body, &item) != nil || item == nil {
		return telemetry.NewCause("invalid picking order item")
	}
	productBody, err := pickingReferenceBody(item["produto"], false)
	if err != nil {
		return err
	}
	product, err := StoreReference(ctx, tx, account, Products.Name, revision, productBody, false)
	if err != nil {
		return err
	}
	typed := pickingOrderItems.typedProjection(true, "i", "raw")
	_, err = tx.Exec(ctx, `INSERT INTO `+pickingOrderItems.Table()+` AS i
 (account_id,picking_order_id,ordinal,raw,revision,synced_at,missed_scans,product_id`+typed.columns+`)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,$6`+typed.values+`
 FROM (SELECT $4::jsonb r) item
 ON CONFLICT (account_id,picking_order_id,ordinal) DO UPDATE SET picking_order_id=excluded.picking_order_id,raw=excluded.raw,
 revision=excluded.revision,synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,`+referenceAssignment("i", "product_id", "raw", "produto")+typed.assignments+`
 WHERE replica.observation_is_current(i.revision,excluded.revision,NULL,NULL)`,
		account, pickingOrderID, ordinal, body, revision, product)
	return err
}
