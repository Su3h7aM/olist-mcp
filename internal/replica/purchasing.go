package replica

import (
	"context"
	"encoding/json"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func purchaseOrderDetailChildren(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	if markers := item["marcadores"]; markers != nil && string(markers) != "null" {
		if err := StorePurchaseOrderMarkers(ctx, tx, account, id, revision, markers); err != nil {
			return err
		}
	}
	return storePurchaseOrderChildren(ctx, tx, account, id, revision, item)
}

func storePurchaseOrderChildren(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	// Each owned collection carries its own observation (D0079): only an array
	// sets it and replaces the rows, and a null or absent field keeps both.
	if err := PurchaseOrders.storeCollection(ctx, tx, account, id, revision, revision, item, "itens", purchaseOrderItems,
		authoritativeObservation, purchaseOrderItemRow); err != nil {
		return err
	}
	return PurchaseOrders.storeCollection(ctx, tx, account, id, revision, revision, item, "parcelas", purchaseOrderInstallments,
		authoritativeObservation, purchaseOrderInstallments.snapshotWriter(0))
}

var purchaseOrderItemRow = purchaseOrderItems.ordinalRow(telemetry.NewCause("invalid purchase order item"), unscopedKey, catalogueRow("produto"))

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

const (
	ListPurchaseOrders      = "ListarOrdensCompraAction"
	GetPurchaseOrder        = "ObterOrdemCompraAction"
	GetPurchaseOrderMarkers = "ObterMarcadoresOrdemCompraAction"

	purchaseOrderListStatusScope   = schemaProperties + "ListarOrdemCompraModelResponse/properties/situacao"
	purchaseOrderDetailStatusScope = schemaProperties + "ObterOrdemCompraModelResponse/properties/situacao"
	purchaseOrderFreightScope      = schemaProperties + "ObterOrdemCompraModelResponse/properties/fretePorConta"
	purchaseOrderMethodScope       = schemaProperties + "OrdemCompraParcelaModelResponse/properties/meioPagamento"
)

var (
	PurchaseOrders            = Resource{Name: "purchase_orders", Label: "Purchase orders", Cadence: cadenceDocuments}
	purchaseOrderItems        = Resource{Name: "purchase_order_items"}
	purchaseOrderInstallments = Resource{Name: "purchase_order_installments"}
)

var purchaseOrderDoc = (&document{Resource: PurchaseOrders, identify: identifier(telemetry.NewCause("invalid purchase order identity")),
	badDetail: telemetry.NewCause("invalid purchase order detail"),
	refs: []docRef{
		{column: "contact_id", target: Contacts, list: "contato"},
		{column: "revenue_expense_category_id", target: revenueExpenseCategories, list: "categoria"},
		{column: "invoice_id", target: invoices, list: "notaFiscal"},
	},
	placeApplied: true, afterList: storePurchaseOrderChildren, afterDetail: purchaseOrderDetailChildren, itemDeps: purchaseOrderItemDeps}).init()

var purchaseOrderTypedFields = []typedField{
	purchaseOrderStatusCodes.integerField(typedField{column: "status", detailPath: "situacao", enum: purchaseOrderDetailStatusScope, listEnum: purchaseOrderListStatusScope}),
	{column: "number", detailPath: "numeroPedido", listPath: "numero"},
	{column: "date", cast: "date", detailPath: "data"},
	{column: "discount_amount", cast: "numeric", detailPath: "desconto"},
	{column: "freight_amount", cast: "numeric", detailPath: "frete"},
	{column: "product_amount", cast: "numeric", detailPath: "totalProdutos"},
	{column: "total_amount", cast: "numeric", detailPath: "totalPedidoCompra"},
	{column: "expected_date", cast: "date", detailPath: "dataPrevista"},
	freightPayerCodes.textField(typedField{column: "freight_payer", detailPath: "fretePorConta", enum: purchaseOrderFreightScope}),
	{column: "notes", detailPath: "observacoes"},
	{column: "internal_notes", detailPath: "observacoesInternas"},
	{column: "sale_freight_amount", cast: "numeric", detailPath: "pvFrete", detailOnly: true},
}

var purchaseOrderItemTypedFields = []typedField{
	{column: "gtin", detailPath: "gtin"},
	{column: "quantity", cast: "numeric", detailPath: "quantidade"},
	{column: "unit_price_amount", cast: "numeric", detailPath: "preco"},
	{column: "ipi", cast: "numeric", detailPath: "ipi"},
}

var purchaseOrderInstallmentTypedFields = []typedField{
	{column: "olist_id", cast: "bigint", detailPath: "id", transform: purchaseOrderZeroUnset},
	{column: "number", cast: "bigint", detailPath: "numero"},
	{column: "days", cast: "bigint", detailPath: "dias"},
	{column: "due_date", cast: "date", detailPath: "dataVencimento"},
	{column: "amount", cast: "numeric", detailPath: "valor"},
	{column: "accounting_account_id", cast: "bigint", detailPath: "contaContabil,id", transform: purchaseOrderZeroUnset},
	codeSlug(paymentInstrumentCodes, typedField{column: "payment_instrument", detailPath: "meioPagamento"}),
	{column: "notes", detailPath: "observacoes"},
}

func purchaseOrderSpecs() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: PurchaseOrders, typedFields: purchaseOrderTypedFields,
			ListOperation: ListPurchaseOrders, DecodePage: purchaseOrderDoc.decodePage, StorePage: purchaseOrderDoc.storeList,
			listReferencePaths: purchaseOrderDoc.listPaths(),
			Collections: []Collection{
				{Child: purchaseOrderItems, Column: "items"},
				{Child: purchaseOrderInstallments, Column: "installments", IDIsData: true},
			},
			MarkerOperation: GetPurchaseOrderMarkers, StoreMarkers: StorePurchaseOrderMarkers,
			Detail: DetailPolicy{
				Operation: GetPurchaseOrder, PendingPredicate: detailPending, PendingDate: recordDate,
				Dependencies:         purchaseOrderDoc.dependencies,
				Store:                purchaseOrderDoc.storeDetail,
				RefreshClearsMarkers: true,
			},
			Relations: purchaseOrderDoc.relations(),
		},
		{
			Resource: purchaseOrderItems, Parent: PurchaseOrders, typedFields: purchaseOrderItemTypedFields,
			Relations: []ResourceRelation{{"purchase_order_id", PurchaseOrders}, {"product_id", Products}, {"service_id", Services}},
		},
		{
			Resource: purchaseOrderInstallments, Parent: PurchaseOrders, typedFields: purchaseOrderInstallmentTypedFields,
			Relations: []ResourceRelation{{"purchase_order_id", PurchaseOrders}},
		},
	}
}

// purchaseOrderItemDeps adds the products that the items of a purchase order name.
func purchaseOrderItemDeps(item fields, add func(string, json.RawMessage)) error {
	items, _, err := childItems(item, "itens")
	if err != nil {
		return err
	}
	for _, body := range items {
		var row fields
		if json.Unmarshal(body, &row) != nil || row == nil {
			return telemetry.NewCause("invalid purchase order item")
		}
		product, err := olistReference(row["produto"])
		if err != nil {
			return err
		}
		catalogueDependency(add, product.Body())
	}
	return nil
}

func purchaseOrderZeroUnset(value string) string {
	return "NULLIF(" + value + ",0)"
}
