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
	StockMovementLogs = Resource{Name: "stock_movement_logs", Label: "Stock movement logs"}
)

func stockTables() []*Table {
	items := &Table{
		Resource:    StockItems,
		typedFields: columns(numeric("balance:saldo reserved:reservado available:disponivel"), text("location:localizacao")),
		Relations:   []ResourceRelation{rel("product_id", Products), rel("service_id", Services)},
		// The two owned collections carry their own observation (D0079). A deposit
		// balance is keyed by the stock position and the deposit: the same deposit
		// carries one balance for every product.
		Collections: []Collection{
			{Child: StockItemDeposits, Column: "deposits", path: "depositos", keyed: &childCollection{
				parentKey: true, detail: true, source: authoritativeObservation, identify: identifyChild,
				identityReference: &ResourceRelation{Column: "deposit_id", Target: deposits}, observe: storeStockDepositAttributes,
			}},
			{Child: StockMovementLogs, Column: "movements"},
		},
		ListOperation: ListStockItems, identify: stockItemIdentity, held: holdNone,
		required: &requiredLink{catalogueColumns, stockItemRecord}, swept: storeListedDepositAttributes,
		Detail: referenceDetail(GetStockItem),
	}
	items.Detail.Children = []string{StockMovementLogs.Name}
	// The detail is the whole set of the balances, so a deposit that it omits is
	// deleted at once.
	items.Detail.Store = (&document{t: items, identify: identifier(telemetry.NewCause("invalid stock item detail")),
		badDetail: telemetry.NewCause("invalid stock item detail"), detailSet: ",detail_loaded=true",
		extra: catalogueColumns, detailValues: stockItemDetailLinks}).storeDetail
	return []*Table{
		items,
		// The name of the deposit is the one of its reference row.
		{Resource: StockItemDeposits, Parent: StockItems, typedFields: numeric("balance:saldo reserved:reservado available:disponivel"),
			Relations: []ResourceRelation{rel("stock_item_id", StockItems), rel("deposit_id", deposits)}},
		{Resource: StockMovementLogs, Parent: StockItems,
			typedFields: columns(
				one(stockMovementTypeCodes.column("type", "tipo")),
				numeric("quantity:quantidade price_amount:preco"),
				timestamps("occurred_at:data"),
				text("notes:observacao user_name:usuario origin:origem origin_description:origemDescricao"),
				// The document that caused the movement is polymorphic, so it is stored
				// as data with no foreign key (D0069).
				text("origin_type:objOrigem"), integers("origin_id:idOrigem"),
			),
			Relations: []ResourceRelation{rel("stock_item_id", StockItems), rel("service_id", Services), rel("deposit_id", deposits)},
			Detail:    DetailPolicy{Operation: ListStockMovementLogs, Window: &stockMovementWindow}},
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

func stockItemDetailLinks(ctx context.Context, tx Tx, account string, revision int64, item fields) ([]any, bool, error) {
	link, present, err := stockCatalogueReference(ctx, tx, account, revision, item["id"])
	return []any{link.product, link.service}, present && !link.empty(), err
}

// The attributes belong to the deposit even when a stock list is the only observation.
func storeListedDepositAttributes(ctx context.Context, tx Tx, r record) error {
	rows, err := r.item.collection("depositos")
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
		if _, err := StoreReference(ctx, tx, r.account, deposits.Name, r.revision, ref, false); err != nil {
			return err
		}
		if err := storeStockDepositAttributes(ctx, tx, r.account, 0, r.revision, item); err != nil {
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
		retire: &retireWindow{column: "occurred_at", from: bounds.RetireFrom, to: bounds.RetireTo},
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
		assign("service_id", link.service)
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

var deposits = Resource{Name: "deposits", Label: "Deposits", Cadence: cadenceReference}

func depositTable() *Table {
	return &Table{Resource: deposits, Reference: true, typedFields: []typedField{descriptionWithEmbeddedName},
		ListOperation: "ListarDepositosAction", Unpaginated: true, Detail: DetailPolicy{Operation: "ObterDepositoAction"}}
}
