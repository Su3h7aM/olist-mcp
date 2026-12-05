package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Parity group H holds stock (docs/replica-parity.md section 4). A stock row is
// the stock position of one product, keyed by the product's Olist ID, so the
// per-deposit balances of the detail and the movement log of that position are
// its children. The movement log has its own route, so it is a child
// collection; the balances arrive inside the detail and are replaced with it.
const (
	ListStockItems        = "ListarEstoqueAction"
	GetStockItem          = "ObterProdutoEstoqueAction"
	ListStockMovementLogs = "ListarLogsMovimentacaoEstoqueAction"

	stockMovementTypeScope = schemaProperties + "LogMovimentacaoEstoqueResponseModel/properties/tipo"

	// stockMovementStart is the reviewed beginning of the movement history. The
	// contract gives no retention and the API version in use has no account with
	// a movement before it, so the whole history starts here. A later observation
	// reads only the recent range again (stockMovementWindow.Recent).
	stockMovementStart  = "2015-01-01"
	stockMovementRecent = 30 * 24 * time.Hour
)

var (
	StockItems = Resource{Name: "stock_items", Label: "Stock", Cadence: cadenceOpen}
	// StockItemDeposits and StockMovementLogs are the two owned collections of a
	// stock position. The names are exported for the tests that cross the window
	// days, as StockItems is.
	StockItemDeposits = Resource{Name: "stock_item_deposits"}
	StockMovementLogs = Resource{Name: "stock_movement_logs"}
)

var (
	// The list names the product as idProduto and the detail names itself as id.
	// The detail adds the product code and its unit; the list adds the SKU.
	stockItemTypedFields = []typedField{
		{column: "name", detailPath: "nome"},
		{column: "sku", detailPath: "sku", listOnly: true, transform: skuKey, clearWhenObserved: true},
		{column: "code", detailPath: "codigo", detailOnly: true, transform: skuKey},
		{column: "unit", detailPath: "unidade", detailOnly: true},
		{column: "balance", cast: "numeric", detailPath: "saldo"},
		{column: "reserved", cast: "numeric", detailPath: "reservado"},
		{column: "available", cast: "numeric", detailPath: "disponivel"},
		{column: "location", detailPath: "localizacao"},
	}
	// DepositoModel of the list and of the detail. The name of the deposit is
	// the one of its reference row.
	stockItemDepositTypedFields = []typedField{
		{column: "balance", cast: "numeric", detailPath: "saldo"},
		{column: "reserved", cast: "numeric", detailPath: "reservado"},
		{column: "available", cast: "numeric", detailPath: "disponivel"},
	}
	stockMovementTypedFields = []typedField{
		stockMovementTypeCodes.textField(typedField{column: "type", detailPath: "tipo", enum: stockMovementTypeScope}),
		{column: "quantity", cast: "numeric", detailPath: "quantidade"},
		{column: "price", cast: "numeric", detailPath: "preco", money: true},
		{column: "date_time", detailPath: "data", transform: invoiceTimestamp},
		{column: "note", detailPath: "observacao"},
		{column: "user_name", detailPath: "usuario"},
		{column: "origin", detailPath: "origem"},
		{column: "origin_description", detailPath: "origemDescricao"},
		// The document that caused the movement is polymorphic, so it is stored
		// as data with no foreign key (D0069).
		{column: "origin_type", detailPath: "objOrigem"},
		{column: "origin_id", cast: "bigint", detailPath: "idOrigem"},
	}
)

func parityGroupH() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: StockItems, typedFields: stockItemTypedFields,
			ListOperation: ListStockItems, DecodePage: DecodeStockItemPage, StorePage: storeStockItemPage,
			Detail: DetailPolicy{
				Operation: GetStockItem, PendingPredicate: detailPending,
				MissingFields: ",detail_loaded=false", Store: storeStockItemDetail,
				Children: []string{StockMovementLogs.Name},
			},
			Relations: []ResourceRelation{{"product_id", Products}, {"service_id", Services}},
			// The two owned collections carry their own observation (D0079).
			Collections: []Collection{
				{Child: StockItemDeposits, Column: "deposits"},
				{Child: StockMovementLogs, Column: "movements"},
			},
		},
		{
			Resource: StockItemDeposits, Parent: StockItems, typedFields: stockItemDepositTypedFields,
			Relations: []ResourceRelation{{"stock_item_id", StockItems}, {"deposit_id", deposits}},
		},
		{
			Resource: StockMovementLogs, Parent: StockItems, typedFields: stockMovementTypedFields,
			Relations: []ResourceRelation{{"stock_item_id", StockItems}, {"product_id", Products}, {"service_id", Services}, {"deposit_id", deposits}},
			Detail:    DetailPolicy{Operation: ListStockMovementLogs, Window: &stockMovementWindow},
		},
	}
}

// stockItemIdentity reads the product that the stock list row names.
func stockItemIdentity(body []byte) (int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("idProduto") <= 0 {
		return 0, telemetry.NewCause("invalid stock item identity")
	}
	return item.id("idProduto"), nil
}

// DecodeStockItemPage reads the page of ListarEstoqueAction. The item schema
// documents no identity named id: the row is the stock of the product it names.
func DecodeStockItemPage(body []byte, limit, offset int64) (ListPage, error) {
	return decodeResourcePage(body, limit, offset, stockItemIdentity)
}

func storeStockItemPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return StockItems.storeLinkedReferenceSweep(ctx, tx, account, page, revision, scan, stockItemIdentity,
		&requiredLink{catalogueColumns, stockItemRecord}, storeListedDepositAttributes, PrimaryRoute)
}

// stockItemRecord resolves the catalogue record of the stock row, which the
// contract writes as a bare ID. The reference row is created when the record is
// not replicated yet, and its sync fills it.
func stockItemRecord(ctx context.Context, tx Tx, account string, revision int64, body []byte) ([]*int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item == nil {
		return nil, telemetry.NewCause("invalid stock item")
	}
	link, present, err := stockCatalogueReference(ctx, tx, account, revision, item["idProduto"])
	if err != nil {
		return nil, err
	}
	if !present || link.empty() {
		return nil, telemetry.NewCause("stock item names no product")
	}
	return link.keys(), nil
}

// storeStockItemDetail writes the stock detail and the per-deposit balances it
// carries. The detail is the whole set of the balances, so a deposit that it
// omits is deleted at once.
func storeStockItemDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 || item.id("id") != upstreamID {
		return telemetry.NewCause("invalid stock item detail")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	link, present, err := stockCatalogueReference(ctx, tx, account, revision, item["id"])
	if err != nil || !present || link.empty() {
		return err
	}
	typed := StockItems.typedProjection(true, "s", "detail")
	_, err = tx.Exec(ctx, `INSERT INTO `+StockItems.Table()+` AS s
 (account_id,olist_id,detail,raw,revision,detail_loaded,detail_pending,detail_checked_at,product_id,service_id`+typed.columns+`)
 SELECT $1,$2,$3,$3,$4,true,false,statement_timestamp(),$5,$6`+typed.values+`
 FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  detail=excluded.detail,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,
  deleted_at=NULL,missed_scans=0,detail_loaded=true,detail_pending=false,
  detail_checked_at=excluded.detail_checked_at,product_id=excluded.product_id,service_id=excluded.service_id,
  olist_updated_at=COALESCE(excluded.olist_updated_at,s.olist_updated_at)`+typed.assignments+`
 WHERE replica.observation_is_current(s.revision,excluded.revision,s.olist_updated_at,excluded.olist_updated_at)`,
		account, upstreamID, body, revision, link.product, link.service)
	if err != nil {
		return err
	}
	rows, err := item.collection("depositos")
	if err != nil || !rows.Present() {
		// An absent array and null are no observation, not an empty collection.
		return err
	}
	// A deposit balance is keyed by the stock position and the deposit: the same
	// deposit carries one balance for every product. Its rows and the observation
	// of the collection belong to the parent's detail response (D0079).
	return StockItemDeposits.storeChildPage(ctx, tx, account, upstreamID, revision, revision,
		ListPage{Items: rows.Rows()}, true, childCollection{
			parentKey: true, detail: true, source: authoritativeObservation, identify: identifyChild,
			identityReference: &ResourceRelation{"deposit_id", deposits},
			observe:           storeStockDepositAttributes,
		})
}

// The attributes belong to the deposit even when a stock list is the only observation.
func storeListedDepositAttributes(ctx context.Context, tx Tx, account string, _ int64, revision int64, body []byte) error {
	var stock fields
	if err := json.Unmarshal(body, &stock); err != nil {
		return err
	}
	rows, err := stock.collection("depositos")
	if err != nil {
		return err
	}
	for _, row := range rows.Rows() {
		item, _, err := identifyChild(row)
		if err != nil {
			return err
		}
		ref, err := olistReference(item["id"])
		if err != nil {
			return err
		}
		if _, err := StoreReference(ctx, tx, account, deposits.Name, revision, ref, false); err != nil {
			return err
		}
		if err := storeStockDepositAttributes(ctx, tx, account, 0, revision, item); err != nil {
			return err
		}
	}
	return nil
}

func storeStockDepositAttributes(ctx context.Context, tx Tx, account string, _, revision int64, item fields) error {
	if item["empresa"] == nil && item["desconsiderar"] == nil && item["nome"] == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE replica.deposits SET
 description=COALESCE(description,$6::jsonb #>> '{}'),
 company=CASE WHEN $4::jsonb IS NOT NULL THEN $4::jsonb #>> '{}' ELSE company END,
 disregard=CASE WHEN $5::jsonb IS NOT NULL THEN ($5::jsonb #>> '{}')::boolean ELSE disregard END,
 stock_attributes_revision=$3
 WHERE account_id=$1 AND olist_id=$2 AND COALESCE(stock_attributes_revision,0)<=$3`,
		account, item.id("id"), revision, item["empresa"], item["desconsiderar"], item["nome"])
	return err
}

// stockMovementWindow is the reviewed range of the movement history. The sync
// sends this range with the request and passes the same bounds to the store, so
// the tombstone can never fall outside what the request really read.
var stockMovementWindow = ChildWindow{
	StartParameter: "dataInicio", EndParameter: "dataFim", Marker: "movements",
	Start: stockMovementStart, Recent: stockMovementRecent, Margin: 2,
	Store: StockMovementLogs.storeStockMovementWindow,
}

// stockReference keeps the reference that one payload field names. An absent
// field, and a partial record without an identity, are no observation, so the
// stored reference stays; null and zero clear it (D0079).
func stockReference(ctx context.Context, tx Tx, account, resource string, revision int64, raw json.RawMessage) (*int64, bool, error) {
	reference, err := olistReferenceOptional(raw)
	if err != nil || !reference.Present() {
		return nil, false, err
	}
	value, err := StoreReference(ctx, tx, account, resource, revision, reference, false)
	return value, true, err
}

// stockCatalogueReference is stockReference for the product or the service that
// a stock payload names.
func stockCatalogueReference(ctx context.Context, tx Tx, account string, revision int64, raw json.RawMessage) (catalogueLink, bool, error) {
	reference, err := olistReferenceOptional(raw)
	if err != nil || !reference.Present() {
		return catalogueLink{}, false, err
	}
	link, err := storeCatalogueReference(ctx, tx, account, revision, reference, "")
	return link, true, err
}

// storeStockMovementWindow replaces one window of the movement log of one stock
// position. The route names the product and answers the standard page, which the
// sync reads to its last page before it calls this store. The log is history: the
// request reaches Margin days past the window to fetch, but only a movement
// inside the window (bounds included) can be retired. A movement in the margin
// that the request only reaches is never touched.
func (r Resource) storeStockMovementWindow(ctx context.Context, tx Tx, account string, stockItemID, parentRevision, revision int64, bounds WindowRange, body []byte) error {
	page, err := DecodeChildPage(body, 0, 0)
	if err != nil {
		return err
	}
	identify := func(body []byte) (fields, int64, error) {
		var item fields
		if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 {
			return nil, 0, telemetry.NewCause("invalid stock movement identity")
		}
		if product := item.id("idProduto"); product < 0 || product > 0 && product != stockItemID {
			return nil, 0, telemetry.NewCause("stock movement product does not match its route")
		}
		return item, item.id("id"), nil
	}
	return r.storeChildPage(ctx, tx, account, stockItemID, parentRevision, revision, page, true, childCollection{
		identify: identify, observe: storeStockMovementLinks,
		retire: &retireWindow{column: "date_time", from: bounds.RetireFrom, to: bounds.RetireTo},
	})
}

// storeStockMovementLinks keeps the catalogue record and the deposit of one movement
// line. A field that the payload omits keeps the stored reference, and an
// explicit null or zero clears it (0097).
func storeStockMovementLinks(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	columns, args := make([]string, 0, 3), []any{id}
	assign := func(column string, value *int64) {
		args = append(args, value)
		columns = append(columns, fmt.Sprintf("%s=$%d", column, len(args)))
	}
	link, present, err := stockCatalogueReference(ctx, tx, account, revision, item["idProduto"])
	if err != nil {
		return err
	}
	if present {
		for i, key := range link.keys() {
			assign(catalogueColumns[i], key)
		}
	}
	deposit, present, err := stockReference(ctx, tx, account, deposits.Name, revision, item["idDeposito"])
	if err != nil {
		return err
	}
	if present {
		assign("deposit_id", deposit)
	}
	if len(columns) == 0 {
		return nil
	}
	_, err = tx.Exec(ctx, `UPDATE replica.stock_movement_logs SET `+strings.Join(columns, ",")+` WHERE id=$1`, args...)
	return err
}
