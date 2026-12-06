package replica

import (
	"context"
	"encoding/json"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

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

func storePurchaseOrderMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var markers []fields
	invalid := telemetry.NewCause("invalid purchase order marker")
	if id <= 0 || json.Unmarshal(body, &markers) != nil || markers == nil {
		return telemetry.NewCause("invalid purchase order markers")
	}
	for _, marker := range markers {
		var description *string
		if marker == nil || marker["descricao"] == nil || json.Unmarshal(marker["descricao"], &description) != nil {
			return invalid
		}
	}
	return PurchaseOrders.storeMarkerArray(ctx, tx, account, id, revision, body, markersAfterList, authoritativeObservation)
}

// storePurchaseOrderDetailMarkers keeps the markers that a detail carries.
func storePurchaseOrderDetailMarkers(ctx context.Context, tx Tx, r record) error {
	if markers := r.item["marcadores"]; markers != nil && string(markers) != "null" {
		return storePurchaseOrderMarkers(ctx, tx, r.account, r.id, r.revision, markers)
	}
	return nil
}

func purchaseOrderZeroUnset(value string) string { return "NULLIF(" + value + ",0)" }

func purchaseOrderTables() []*Table {
	status := purchaseOrderStatusCodes.integer("status", "situacao", purchaseOrderDetailStatusScope)
	status.listEnum = purchaseOrderListStatusScope
	unset := func(column, path string) typedField {
		return typedField{column: column, cast: "bigint", detailPath: path, transform: purchaseOrderZeroUnset}
	}
	orders := &Table{
		Resource: PurchaseOrders,
		typedFields: columns(
			one(status),
			[]typedField{{column: "number", detailPath: "numeroPedido", listPath: "numero"}},
			dates("date:data"),
			numeric("discount_amount:desconto freight_amount:frete product_amount:totalProdutos total_amount:totalPedidoCompra"),
			dates("expected_date:dataPrevista"),
			one(freightPayerCodes.column("freight_payer", "fretePorConta", purchaseOrderFreightScope)),
			text("notes:observacoes internal_notes:observacoesInternas"),
			detailOnly(numeric("sale_freight_amount:pvFrete")),
		),
		Relations: []ResourceRelation{
			ref("contact_id", Contacts, "contato"),
			ref("revenue_expense_category_id", revenueExpenseCategories, "categoria"),
			ref("invoice_id", invoices, "notaFiscal"),
		},
		// Each owned collection carries its own observation (D0079): only an array
		// sets it and replaces the rows, and a list item carries them too.
		Collections: []Collection{
			{Child: purchaseOrderItems, Column: "items", path: "itens", strict: true, onList: true, whole: true},
			{Child: purchaseOrderInstallments, Column: "installments", IDIsData: true, path: "parcelas", strict: true, onList: true, whole: true},
		},
		ListOperation: ListPurchaseOrders, MarkerOperation: GetPurchaseOrderMarkers, StoreMarkers: storePurchaseOrderMarkers,
		hook: storePurchaseOrderDetailMarkers,
		// A row that the page did not write takes no sweep position.
		doc: &document{identify: identifier(telemetry.NewCause("invalid purchase order identity")),
			badDetail: telemetry.NewCause("invalid purchase order detail"), placeApplied: true, itemDeps: purchaseOrderItemDeps},
	}
	orders.Detail = DetailPolicy{Operation: GetPurchaseOrder, PendingPredicate: detailPending, PendingDate: recordDate,
		Dependencies: orders.doc.dependencies, RefreshClearsMarkers: true}
	return []*Table{
		orders,
		{Resource: purchaseOrderItems, Key: KeyPosition, Parent: PurchaseOrders, rows: unscopedKey, invalid: telemetry.NewCause("invalid purchase order item"),
			typedFields: columns(text("gtin"), numeric("quantity:quantidade unit_price_amount:preco ipi")),
			Relations:   relations(rel("purchase_order_id", PurchaseOrders), catalogueRefs("produto"))},
		{Resource: purchaseOrderInstallments, Key: KeyPosition, Parent: PurchaseOrders, rows: snapshotRows,
			typedFields: columns(
				one(unset("olist_id", "id")),
				integers("number:numero days:dias"), dates("due_date:dataVencimento"), numeric("amount:valor"),
				[]typedField{unset("accounting_account_id", "contaContabil,id"),
					codeSlug(paymentInstrumentCodes, typedField{column: "payment_instrument", detailPath: "meioPagamento"})},
				text("notes:observacoes"),
			),
			Relations: []ResourceRelation{rel("purchase_order_id", PurchaseOrders)}},
	}
}

// purchaseOrderItemDeps adds the products that the items of a purchase order name.
func purchaseOrderItemDeps(item fields, add func(string, json.RawMessage)) error {
	items, _, err := ownedRows(item["itens"], false)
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
