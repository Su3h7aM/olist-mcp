package replica

import (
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
	PurchaseOrders               = Resource{Name: "purchase_orders", Label: "Purchase orders", Cadence: cadenceDocuments}
	purchaseOrderItems           = Resource{Name: "purchase_order_items"}
	purchaseOrderInstallments    = Resource{Name: "purchase_order_installments"}
	purchaseOrderReferenceFields = []payloadRelation{
		{ResourceRelation{"contact_id", Contacts}, "contato", true},
		{financeCategory.ResourceRelation, financeCategory.path, true},
		{ResourceRelation{"invoice_id", invoices}, "notaFiscal", true},
	}
)

var purchaseOrderTypedFields = []typedField{
	purchaseOrderStatusCodes.integerField(typedField{column: "status", detailPath: "situacao", enum: purchaseOrderDetailStatusScope, listEnum: purchaseOrderListStatusScope}),
	{column: "number", detailPath: "numeroPedido", listPath: "numero"},
	{column: "date", cast: "date", detailPath: "data"},
	{column: "discount_amount", cast: "numeric", detailPath: "desconto", money: true},
	{column: "freight_amount", cast: "numeric", detailPath: "frete", money: true},
	{column: "product_amount", cast: "numeric", detailPath: "totalProdutos", money: true},
	{column: "total_amount", cast: "numeric", detailPath: "totalPedidoCompra", money: true},
	{column: "expected_date", cast: "date", detailPath: "dataPrevista"},
	freightPayerCodes.textField(typedField{column: "freight_payer", detailPath: "fretePorConta", enum: purchaseOrderFreightScope}),
	{column: "notes", detailPath: "observacoes"},
	{column: "internal_notes", detailPath: "observacoesInternas"},
	{column: "sale_freight_amount", cast: "numeric", detailPath: "pvFrete", detailOnly: true, money: true},
}

var purchaseOrderItemTypedFields = []typedField{
	{column: "gtin", detailPath: "gtin"},
	{column: "quantity", cast: "numeric", detailPath: "quantidade"},
	{column: "unit_price_amount", cast: "numeric", detailPath: "preco", money: true},
	{column: "ipi", cast: "numeric", detailPath: "ipi"},
}

var purchaseOrderInstallmentTypedFields = []typedField{
	{column: "olist_id", cast: "bigint", detailPath: "id", transform: purchaseOrderZeroUnset},
	{column: "number", cast: "bigint", detailPath: "numero"},
	{column: "days", cast: "bigint", detailPath: "dias"},
	{column: "due_date", cast: "date", detailPath: "dataVencimento"},
	{column: "amount", cast: "numeric", detailPath: "valor", money: true},
	{column: "accounting_account_id", cast: "bigint", detailPath: "contaContabil,id", transform: purchaseOrderZeroUnset},
	codeSlug(paymentInstrumentCodes, typedField{column: "payment_instrument", detailPath: "meioPagamento"}),
	{column: "notes", detailPath: "observacoes"},
}

func parityGroupN() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: PurchaseOrders, typedFields: purchaseOrderTypedFields,
			ListOperation: ListPurchaseOrders, DecodePage: DecodePurchaseOrderPage, StorePage: storePurchaseOrderPage,
			listReferencePaths: payloadListReferencePaths(purchaseOrderReferenceFields...),
			Collections: []Collection{
				{Child: purchaseOrderItems, Column: "items"},
				{Child: purchaseOrderInstallments, Column: "installments", IDIsData: true},
			},
			MarkerOperation: GetPurchaseOrderMarkers, StoreMarkers: StorePurchaseOrderMarkers,
			Detail: DetailPolicy{
				Operation: GetPurchaseOrder, PendingPredicate: detailPending, PendingDate: recordDate,
				Dependencies:         purchaseOrderDependencies,
				Store:                storePurchaseOrderDetail,
				RefreshClearsMarkers: true,
			},
			Relations: []ResourceRelation{
				{"contact_id", Contacts}, financeCategory.ResourceRelation, {"invoice_id", invoices},
			},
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

// purchaseOrderFields accepts keys that the contract does not document. The raw
// payload keeps them for the next vocabulary review.
func purchaseOrderFields(body []byte) (fields, int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid purchase order identity")
	}
	return item, item.id("id"), nil
}

func DecodePurchaseOrderPage(body []byte, limit, offset int64) (ListPage, error) {
	var shape map[string]json.RawMessage
	if json.Unmarshal(body, &shape) != nil || shape == nil {
		return ListPage{}, responseShapeFailure(telemetry.NewCause("expected a paginated list object"), body)
	}
	items, itemsOK := shape["itens"]
	pagination, paginationOK := shape["paginacao"]
	if !itemsOK || !paginationOK {
		return ListPage{}, responseShapeFailure(telemetry.NewCause("expected itens and paginacao in the list object"), body)
	}
	// Keep the shared pagination and count checks. Olist can add envelope keys.
	clean, err := json.Marshal(map[string]json.RawMessage{"itens": items, "paginacao": pagination})
	if err != nil {
		return ListPage{}, err
	}
	return decodeResourcePage(clean, limit, offset, func(item []byte) (int64, error) {
		_, id, err := purchaseOrderFields(item)
		return id, err
	})
}

// purchaseOrderReferences reads the documented object and the scalar ID shape
// of each reference. Olist uses 0 for an unset integer reference: the store
// clears the stored key, and a key that the observation omits keeps it.
func purchaseOrderReferences(item fields) ([]reference, error) {
	refs := make([]reference, 0, len(purchaseOrderReferenceFields))
	for _, field := range purchaseOrderReferenceFields {
		value, err := olistReference(item[field.path])
		if err != nil {
			return nil, err
		}
		refs = append(refs, reference{column: field.Column, resource: field.Target.Name, value: value})
	}
	return refs, nil
}

func purchaseOrderDependencies(body []byte) ([]Dependency, error) {
	item, _, err := purchaseOrderFields(body)
	if err != nil {
		return nil, err
	}
	refs, err := purchaseOrderReferences(item)
	if err != nil {
		return nil, err
	}
	deps := make([]Dependency, 0, len(refs)+2)
	seen := make(map[Dependency]bool)
	add := func(resource string, body json.RawMessage) {
		dep := Dependency{Resource: resource, ID: ReferenceID(body)}
		if dep.ID > 0 && !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	for _, ref := range refs {
		add(ref.resource, ref.value.Body())
	}
	items, _, err := childItems(item, "itens")
	if err != nil {
		return nil, err
	}
	for _, body := range items {
		var row fields
		if json.Unmarshal(body, &row) != nil || row == nil {
			return nil, telemetry.NewCause("invalid purchase order item")
		}
		product, err := olistReference(row["produto"])
		if err != nil {
			return nil, err
		}
		catalogueDependency(add, product.Body())
	}
	return deps, nil
}

func purchaseOrderZeroUnset(value string) string {
	return "NULLIF(" + value + ",0)"
}
