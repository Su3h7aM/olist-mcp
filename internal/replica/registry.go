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
	Parent    Resource
	Relations []ResourceRelation
	Reference bool
	// Singleton marks a resource with one record per account, Olist ID 1.
	Singleton       bool
	ListOperation   string
	Unpaginated     bool
	UpdateFilter    string
	FormatUpdate    func(time.Time) string
	DecodePage      func([]byte, int64, int64) (ListPage, error)
	StorePage       func(context.Context, Tx, string, ListPage, int64, int64, bool) error
	Detail          DetailPolicy
	typedFields     []typedField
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
	UpdateField                 string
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
	InvalidateMarkers bool
}

const (
	updateFilter        = "dataAtualizacao"
	detailPending       = "detail_pending"
	financialActive     = "(status IN ('aberto','parcial','atrasadas'))"
	financialOrder      = "issue_date DESC NULLS LAST,olist_id DESC"
	referenceOrder      = "list_revision DESC NULLS LAST,olist_id DESC"
	detailSweepBatch    = 20
	detailSweepInterval = time.Hour
)

const (
	OrdersName   = "orders"
	ContactsName = "contacts"
	ProductsName = "products"
)

// Orders is the order list with the order details.
var Orders = Resource{Name: OrdersName, Label: "Orders", Interval: 15 * time.Minute}

// Receivables covers the receivable list and details.
var Receivables = Resource{Name: "receivables", Label: "Receivables", Interval: 15 * time.Minute}

// Payables covers the payable list and details.
var Payables = Resource{Name: "payables", Label: "Payables", Interval: 15 * time.Minute}

// Contacts and Products cover their standalone lists and details.
var (
	Contacts = Resource{Name: ContactsName, Label: "Contacts", Interval: 15 * time.Minute}
	Products = Resource{Name: ProductsName, Label: "Products", Interval: 15 * time.Minute}
)

var (
	carriers                 = Resource{Name: "carriers"}
	sellers                  = Resource{Name: "sellers", Label: "Sellers", Interval: 15 * time.Minute}
	ecommerce                = Resource{Name: "ecommerce"}
	deposits                 = Resource{Name: "deposits", Label: "Deposits", Interval: 15 * time.Minute}
	shippingMethods          = Resource{Name: "shipping_methods"}
	freightMethods           = Resource{Name: "freight_methods"}
	priceLists               = Resource{Name: "price_lists"}
	transactionTypes         = Resource{Name: "transaction_types"}
	intermediaries           = Resource{Name: "intermediaries", Label: "Intermediaries", Interval: 15 * time.Minute}
	receivingMethods         = Resource{Name: "receiving_methods"}
	paymentTypes             = Resource{Name: "payment_types"}
	paymentMethods           = Resource{Name: "payment_methods"}
	revenueExpenseCategories = Resource{Name: "revenue_expense_categories", Label: "Revenue and expense categories", Interval: 15 * time.Minute}
	invoices                 = Resource{Name: "invoices"}
	orderItems               = Resource{Name: "order_items"}
)

var registry []ResourceSpec

var standardDetailRefresh = DetailRefresh{Batch: detailSweepBatch, Interval: detailSweepInterval}

func init() {
	// Bind the storage methods after the resource identities are initialized.
	registry = []ResourceSpec{
		{
			Resource: Orders, typedFields: []typedField{
				{column: "order_number", cast: "bigint", detailPath: "numeroPedido"},
				{column: "status", cast: "bigint", detailPath: "situacao"},
				{column: "origin", cast: "bigint", detailPath: "origemPedido"},
				{column: "total_value", cast: "numeric", detailPath: "valorTotalPedido", listPath: "valor"},
				{column: "created_at", detailPath: "data", listPath: "dataCriacao"},
				{column: "ecommerce_order_number", detailPath: "ecommerce,numeroPedidoEcommerce"},
			}, ListOperation: ListOrders, UpdateFilter: updateFilter, FormatUpdate: dateOnly,
			DecodePage: DecodeOrderPage, StorePage: StoreOrderPage, MarkerOperation: GetOrderMarkers, StoreMarkers: StoreMarkers,
			Detail: DetailPolicy{Operation: GetOrder, ActivePredicate: "(status IN (0,3,4,7))", PendingPredicate: detailPending,
				OrderBy: "created_at DESC NULLS LAST,olist_id DESC", MissingFields: ",markers=CASE WHEN markers_revision>$4 THEN markers END", MissingGuard: " AND write_revision <= $4",
				Dependencies: OrderDependencies, Store: StoreOrderDetail, Refresh: standardDetailRefresh},
			Relations: []ResourceRelation{
				{"customer_id", Contacts}, {"carrier_id", carriers}, {"seller_id", sellers}, {"ecommerce_id", ecommerce},
				{"deposit_id", deposits}, {"shipping_method_id", shippingMethods}, {"freight_method_id", freightMethods},
				{"price_list_id", priceLists}, {"transaction_type_id", transactionTypes}, {"intermediary_id", intermediaries},
				{"receiving_method_id", receivingMethods}, {"payment_method_id", paymentMethods},
				{"revenue_expense_category_id", revenueExpenseCategories}, {"invoice_id", invoices},
			},
		},
		{
			Resource: Receivables, typedFields: append(slices.Clone(financialTypedFields), typedField{column: "bank_number", detailPath: "numeroBanco"}), ListOperation: ReceivableAccount.ListOperation, UpdateFilter: updateFilter, FormatUpdate: FormatReceivableUpdate,
			DecodePage: ReceivableAccount.DecodePage, StorePage: ReceivableAccount.StorePage,
			MarkerOperation: ReceivableAccount.MarkerOperation, StoreMarkers: ReceivableAccount.StoreMarkers,
			Detail: DetailPolicy{Operation: ReceivableAccount.DetailOperation, ActivePredicate: financialActive, PendingPredicate: detailPending,
				OrderBy: financialOrder, MissingFields: ",markers=CASE WHEN markers_revision>$4 THEN markers END", Dependencies: ReceivableAccount.Dependencies, Store: ReceivableAccount.StoreDetail, Refresh: standardDetailRefresh},
			Relations: []ResourceRelation{{"contact_id", Contacts}, {"revenue_expense_category_id", revenueExpenseCategories}, {ReceivableAccount.methodColumn, receivingMethods}},
		},
		{
			Resource: Contacts, Reference: true, typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "code", detailPath: "codigo"},
				{column: "tax_id", detailPath: "cpfCnpj"},
				{column: "status", detailPath: "situacao"},
				{column: "person_type", detailPath: "tipoPessoa"},
				{column: "email", detailPath: "email"},
				{column: "phone", detailPath: "telefone"},
			}, ListOperation: ListContacts, UpdateFilter: updateFilter, FormatUpdate: dateTime,
			DecodePage: DecodeContactProductPage, StorePage: Contacts.StoreReferencePage,
			Detail: DetailPolicy{Operation: GetContact, UpdateField: updateFilter, ActivePredicate: "(list_item->>'situacao' IN ('A','B'))", PendingPredicate: detailPending,
				OrderBy: referenceOrder, MissingFields: ",detail_loaded=false", Store: Contacts.StoreReferenceDetail, Refresh: standardDetailRefresh},
		},
		{
			Resource: Products, Reference: true, typedFields: []typedField{
				{column: "name", detailPath: "descricao"},
				{column: "sku", detailPath: "sku"},
				{column: "status", detailPath: "situacao"},
				{column: "type", detailPath: "tipo"},
				{column: "price", cast: "numeric", detailPath: "precos,preco"},
				{column: "brand", detailPath: "marca,nome", detailOnly: true},
			}, ListOperation: ListProducts, UpdateFilter: "dataAlteracao", FormatUpdate: dateTime,
			DecodePage: DecodeContactProductPage, StorePage: Products.StoreReferencePage,
			Detail: DetailPolicy{Operation: GetProduct, ActivePredicate: "(list_item->>'situacao' = 'A')", PendingPredicate: detailPending,
				OrderBy: referenceOrder, MissingFields: ",detail_loaded=false", Store: Products.StoreReferenceDetail, Refresh: standardDetailRefresh},
		},
		{
			Resource: Payables, typedFields: financialTypedFields, ListOperation: PayableAccount.ListOperation, DecodePage: PayableAccount.DecodePage, StorePage: PayableAccount.StorePage,
			MarkerOperation: PayableAccount.MarkerOperation, StoreMarkers: PayableAccount.StoreMarkers,
			Detail: DetailPolicy{Operation: PayableAccount.DetailOperation, ActivePredicate: financialActive, PendingPredicate: detailPending,
				OrderBy: financialOrder, MissingFields: ",markers=CASE WHEN markers_revision>$4 THEN markers END",
				Dependencies: PayableAccount.Dependencies, Store: PayableAccount.StoreDetail,
				Refresh: DetailRefresh{Batch: detailSweepBatch, Interval: detailSweepInterval, InvalidateMarkers: true}},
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
		{Resource: receivingMethods, Reference: true, Detail: DetailPolicy{Operation: "ObterFormaRecebimentoAction"}},
		{Resource: paymentTypes, Reference: true, Detail: DetailPolicy{Operation: "ObterFormaPagamentoAction"}},
		{Resource: paymentMethods, Reference: true},
		{Resource: invoices, Reference: true, Detail: DetailPolicy{Operation: "ObterNotaFiscalAction"}},
	}
	registry = append(registry, groupCResources()...)
	registry = append(registry, groupMResources()...)
}

var financialTypedFields = []typedField{
	{column: "status", detailPath: "situacao"},
	{column: "issue_date", cast: "date", detailPath: "data"},
	{column: "due_date", cast: "date", detailPath: "dataVencimento"},
	{column: "document_number", detailPath: "numeroDocumento"},
	{column: "document_series", detailPath: "serieDocumento"},
	{column: "value", cast: "numeric", detailPath: "valor"},
	{column: "balance", cast: "numeric", detailPath: "saldo"},
	{column: "paid_amount", cast: "numeric", detailPath: "valorPago", detailOnly: true},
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
func (r Resource) TableName() string { return r.Name }
