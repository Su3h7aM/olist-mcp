package replica

import (
	"context"
	"slices"
	"time"
)

// ResourceSpec links a replica table to the operations that load it. A resource
// with no list operation is loaded through its parent or as a dependency.
type ResourceSpec struct {
	Resource
	Parent          Resource
	Relations       []ResourceRelation
	Reference       bool
	ListOperation   string
	Unpaginated     bool
	UpdateFilter    string
	FormatUpdate    func(time.Time) string
	DecodePage      func([]byte, int64, int64) (ListPage, error)
	StorePage       func(context.Context, Tx, string, ListPage, int64, int64, bool) error
	Detail          DetailPolicy
	MarkerOperation string
	StoreMarkers    func(context.Context, Tx, string, int64, int64, []byte) error
}

// ResourceRelation describes a foreign key to the target resource's id.
type ResourceRelation struct {
	Column string
	Target Resource
}

// DetailPolicy describes which detail to fetch and how to apply its observation.
// A detail operation without a store function is fetched only as a dependency.
type DetailPolicy struct {
	Operation                   string
	ActivePredicate             string
	PendingPredicate            string
	OrderBy                     string
	MissingFields, MissingGuard string
	Dependencies                func([]byte) ([]Dependency, error)
	Store                       func(context.Context, Tx, string, int64, int64, []byte) error
	Refresh                     DetailRefresh
}

// DetailRefresh describes a bounded sweep of records whose list did not change.
type DetailRefresh struct {
	Batch             int
	Interval          time.Duration
	Predicate         string
	InvalidateMarkers bool
}

const (
	updateFilter    = "dataAtualizacao"
	detailPending   = "detail_pending"
	financialActive = "(status IN ('aberto','parcial','atrasadas'))"
	financialOrder  = "issue_date DESC NULLS LAST,olist_id DESC"
	referenceOrder  = "list_revision DESC NULLS LAST,olist_id DESC"
	clearMarkers    = ",markers=NULL"
)

// Orders is the order list with the order details.
var Orders = Resource{Name: "pedido", tableName: "orders", Label: "Orders", Interval: 15 * time.Minute}

// Receivables covers the receivable list and details.
var Receivables = Resource{Name: "conta_receber", tableName: "receivables", Label: "Receivables", Interval: 15 * time.Minute}

// Payables covers the payable list and details.
var Payables = Resource{Name: "conta_pagar", tableName: "payables", Label: "Payables", Interval: 15 * time.Minute}

// Contacts and Products cover their standalone lists and details.
var (
	Contacts = Resource{Name: "contato", tableName: "contacts", Label: "Contacts", Interval: 15 * time.Minute}
	Products = Resource{Name: "produto", tableName: "products", Label: "Products", Interval: 15 * time.Minute}
)

var (
	carriers                 = Resource{Name: "transportador", tableName: "carriers"}
	sellers                  = Resource{Name: "seller", tableName: "sellers", Label: "Sellers", Interval: 15 * time.Minute}
	ecommerce                = Resource{Name: "ecommerce", tableName: "ecommerce"}
	deposits                 = Resource{Name: "deposit", tableName: "deposits", Label: "Deposits", Interval: 15 * time.Minute}
	shippingMethods          = Resource{Name: "forma_envio", tableName: "shipping_methods"}
	freightMethods           = Resource{Name: "forma_frete", tableName: "freight_methods"}
	priceLists               = Resource{Name: "lista_preco", tableName: "price_lists"}
	transactionTypes         = Resource{Name: "natureza_operacao", tableName: "transaction_types"}
	intermediaries           = Resource{Name: "intermediador", tableName: "intermediaries"}
	receivingMethods         = Resource{Name: "forma_recebimento", tableName: "receiving_methods"}
	paymentTypes             = Resource{Name: "forma_pagamento", tableName: "payment_types"}
	paymentMethods           = Resource{Name: "meio_pagamento", tableName: "payment_methods"}
	revenueExpenseCategories = Resource{Name: "categoria_receita_despesa", tableName: "revenue_expense_categories"}
	invoices                 = Resource{Name: "nota_fiscal", tableName: "invoices"}
	orderItems               = Resource{Name: "order_items", tableName: "order_items"}
)

var registry []ResourceSpec

func init() {
	// Bind the storage methods after the resource identities are initialized.
	registry = []ResourceSpec{
		{
			Resource: Orders, ListOperation: ListOrders, UpdateFilter: updateFilter, FormatUpdate: dateOnly,
			DecodePage: DecodeOrderPage, StorePage: StoreOrderPage, MarkerOperation: GetOrderMarkers, StoreMarkers: StoreMarkers,
			Detail: DetailPolicy{Operation: GetOrder, ActivePredicate: "(status IN (0,3,4,7))", PendingPredicate: detailPending,
				OrderBy: "created_at DESC NULLS LAST,olist_id DESC", MissingFields: clearMarkers, MissingGuard: " AND write_revision <= $4",
				Dependencies: OrderDependencies, Store: StoreOrderDetail},
			Relations: []ResourceRelation{
				{"customer_id", Contacts}, {"carrier_id", carriers}, {"seller_id", sellers}, {"ecommerce_id", ecommerce},
				{"deposit_id", deposits}, {"shipping_method_id", shippingMethods}, {"freight_method_id", freightMethods},
				{"price_list_id", priceLists}, {"transaction_type_id", transactionTypes}, {"intermediary_id", intermediaries},
				{"receiving_method_id", receivingMethods}, {"payment_method_id", paymentMethods},
				{"revenue_expense_category_id", revenueExpenseCategories}, {"invoice_id", invoices},
			},
		},
		{
			Resource: Receivables, ListOperation: ReceivableAccount.ListOperation, UpdateFilter: updateFilter, FormatUpdate: FormatReceivableUpdate,
			DecodePage: ReceivableAccount.DecodePage, StorePage: ReceivableAccount.StorePage,
			MarkerOperation: ReceivableAccount.MarkerOperation, StoreMarkers: ReceivableAccount.StoreMarkers,
			Detail: DetailPolicy{Operation: ReceivableAccount.DetailOperation, ActivePredicate: financialActive, PendingPredicate: detailPending,
				OrderBy: financialOrder, MissingFields: clearMarkers, Dependencies: ReceivableAccount.Dependencies, Store: ReceivableAccount.StoreDetail},
			Relations: []ResourceRelation{{"contact_id", Contacts}, {"revenue_expense_category_id", revenueExpenseCategories}, {ReceivableAccount.methodColumn, receivingMethods}},
		},
		{
			Resource: Contacts, Reference: true, ListOperation: ListContacts, UpdateFilter: updateFilter, FormatUpdate: dateTime,
			DecodePage: DecodeContactProductPage, StorePage: Contacts.StoreReferencePage,
			Detail: DetailPolicy{Operation: GetContact, ActivePredicate: "(list_item->>'situacao' IN ('A','B'))", PendingPredicate: detailPending,
				OrderBy: referenceOrder, MissingFields: ",detail_loaded=false", Store: Contacts.StoreReferenceDetail},
		},
		{
			Resource: Products, Reference: true, ListOperation: ListProducts, UpdateFilter: "dataAlteracao", FormatUpdate: dateTime,
			DecodePage: DecodeContactProductPage, StorePage: Products.StoreReferencePage,
			Detail: DetailPolicy{Operation: GetProduct, ActivePredicate: "(list_item->>'situacao' = 'A')", PendingPredicate: detailPending,
				OrderBy: referenceOrder, MissingFields: ",detail_loaded=false", Store: Products.StoreReferenceDetail},
		},
		{
			Resource: Payables, ListOperation: PayableAccount.ListOperation, DecodePage: PayableAccount.DecodePage, StorePage: PayableAccount.StorePage,
			MarkerOperation: PayableAccount.MarkerOperation, StoreMarkers: PayableAccount.StoreMarkers,
			Detail: DetailPolicy{Operation: PayableAccount.DetailOperation, ActivePredicate: financialActive, PendingPredicate: detailPending,
				OrderBy: financialOrder, MissingFields: ",detail_checked_at=statement_timestamp(),markers=CASE WHEN markers_revision<$4 THEN NULL ELSE markers END",
				Dependencies: PayableAccount.Dependencies, Store: PayableAccount.StoreDetail,
				Refresh: DetailRefresh{Batch: 20, Interval: time.Hour, Predicate: "NOT detail_pending AND detail_checked_at < $2 AND scan_revision=$3", InvalidateMarkers: true}},
			Relations: []ResourceRelation{{"contact_id", Contacts}, {"revenue_expense_category_id", revenueExpenseCategories}, {PayableAccount.methodColumn, paymentTypes}},
		},
		{Resource: orderItems, Parent: Orders, Relations: []ResourceRelation{{"order_id", Orders}, {"product_id", Products}}},
		{Resource: carriers, Reference: true},
		{Resource: sellers, Reference: true, ListOperation: "ListarVendedoresAction",
			DecodePage: decodeReferencePage, StorePage: sellers.storeStandaloneReferencePage},
		{Resource: ecommerce, Reference: true},
		{Resource: deposits, Reference: true, ListOperation: "ListarDepositosAction", Unpaginated: true,
			DecodePage: decodeReferenceArray, StorePage: deposits.storeStandaloneReferencePage, Detail: DetailPolicy{Operation: "ObterDepositoAction"}},
		{Resource: shippingMethods, Reference: true, Detail: DetailPolicy{Operation: "ObterFormaEnvioAction"}},
		{Resource: freightMethods, Reference: true},
		{Resource: priceLists, Reference: true, Detail: DetailPolicy{Operation: "ObterListaDePrecosAction"}},
		{Resource: transactionTypes, Reference: true},
		{Resource: intermediaries, Reference: true, Detail: DetailPolicy{Operation: "ObterIntermediadorAction"}},
		{Resource: receivingMethods, Reference: true, Detail: DetailPolicy{Operation: "ObterFormaRecebimentoAction"}},
		{Resource: paymentTypes, Reference: true, Detail: DetailPolicy{Operation: "ObterFormaPagamentoAction"}},
		{Resource: paymentMethods, Reference: true},
		{Resource: revenueExpenseCategories, Reference: true},
		{Resource: invoices, Reference: true, Detail: DetailPolicy{Operation: "ObterNotaFiscalAction"}},
	}
}

func dateOnly(t time.Time) string { return t.Format(time.DateOnly) }
func dateTime(t time.Time) string { return t.Format(time.DateTime) }

// Registry returns the resource descriptions in registration order.
func Registry() []ResourceSpec {
	specs := slices.Clone(registry)
	for i := range specs {
		specs[i].Relations = slices.Clone(specs[i].Relations)
	}
	return specs
}

// ResourceByName looks up a resource by its persistent identifier.
func ResourceByName(name string) (ResourceSpec, bool) {
	for _, spec := range registry {
		if spec.Name == name {
			spec.Relations = slices.Clone(spec.Relations)
			return spec, true
		}
	}
	return ResourceSpec{}, false
}

// TableName returns the unqualified English SQL table name.
func (r Resource) TableName() string { return r.tableName }
