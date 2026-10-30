package replicasync

import "github.com/su3h7am/olist-mcp/internal/replicaingest"

// AllEndpoints is the shared registry of root and child specifications.
func AllEndpoints() []Endpoint {
	var endpoints []Endpoint
	for _, stage := range [][]Endpoint{Stage0Endpoints(), Stage1Endpoints(), Stage2Endpoints(), Stage3Endpoints(), ChildrenEndpoints()} {
		endpoints = append(endpoints, stage...)
	}
	return endpoints
}

func Stage3Endpoints() []Endpoint {
	return []Endpoint{
		{Name: "revenue_expense_categories", Mode: ModeDimension, Stage: 3, Path: "/categorias-receita-despesa", Paged: true, Items: "itens", Write: replicaingest.WriteReferenceRevenueCategory},
		{Name: "shipping_methods", Mode: ModeDimension, Stage: 3, Path: "/formas-envio", Paged: true, Items: "itens", Write: replicaingest.WriteReferenceShippingMethod},
		{Name: "payment_methods", Mode: ModeDimension, Stage: 3, Path: "/formas-pagamento", Paged: true, Items: "itens", Write: replicaingest.WriteReferencePaymentMethod},
		{Name: "receipt_methods", Mode: ModeDimension, Stage: 3, Path: "/formas-recebimento", Paged: true, Items: "itens", Write: replicaingest.WriteReferenceReceiptMethod},
		{Name: "intermediaries", Mode: ModeDimension, Stage: 3, Path: "/intermediadores", Paged: true, Items: "itens", Write: replicaingest.WriteReferenceIntermediary},
		{Name: "price_lists", Mode: ModeDimension, Stage: 3, Path: "/listas-precos", Paged: true, Items: "itens", Write: replicaingest.WriteReferencePriceList},
		{Name: "purchase_order", Mode: ModeWindow, WindowFrom: "dataInicial", WindowTo: "dataFinal", Stage: 3, Path: "/ordem-compra", Paged: true, Items: "itens", Write: replicaingest.WriteReferencePurchaseOrder},
	}
}
