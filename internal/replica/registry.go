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
	Singleton     bool
	ListOperation string
	// PartitionFilter is a required enum filter. A sweep covers every enum value.
	PartitionFilter string
	Unpaginated     bool
	UpdateFilter    string
	FormatUpdate    func(time.Time) string
	DecodePage      func([]byte, int64, int64) (ListPage, error)
	StorePage       func(context.Context, Tx, string, ListPage, int64, int64, bool) error
	// StoreParentPage stores one page of a list whose route names its parent.
	StoreParentPage func(context.Context, Tx, string, int64, int64, ListPage, bool) error
	Detail          DetailPolicy
	// Collections are the owned collections that a response of this resource
	// carries. A collection without a declaration has no observation (D0079).
	Collections        []Collection
	typedFields        []typedField
	listReferencePaths map[string]string
	// ChildOperations are the routes of a child whose identity is the parent
	// ID. The sync fills the rows from the parent response, so it schedules no
	// job for them; the registry records them for the parity test.
	ChildOperations   []string
	MarkerOperation   string
	StoreMarkers      func(context.Context, Tx, string, int64, int64, []byte) error
	onReferenceDetail referenceObservation
}

// ResourceRelation describes a foreign key to the target resource's id.
type ResourceRelation struct {
	Column string
	Target Resource
}

// Collection describes an owned collection of a parent response (D0073): the
// child table that holds its rows, the reviewed relation name that prefixes its
// observation columns, and what an absent field means (D0079).
type Collection struct {
	Child Resource
	// Column is the reviewed relation name of the child ("items", "kit").
	Column string
	// AbsentEmpty marks an absent field as a complete empty collection. Only the
	// contract or a live capture can prove that; the default is no observation.
	AbsentEmpty bool
}

// ObservationColumn names one bookkeeping column of the collection.
func (c Collection) ObservationColumn(suffix string) string { return c.Column + "_" + suffix }

type payloadRelation struct {
	ResourceRelation
	path string
	list bool
}

func payloadListReferencePaths(refs ...payloadRelation) map[string]string {
	paths := make(map[string]string, len(refs))
	for _, ref := range refs {
		if ref.list {
			paths[ref.Column] = ref.path
		}
	}
	return paths
}

// ChildStore replaces a complete child collection under one parent. The parent
// revision fences a child observation that started before a newer parent write.
type ChildStore func(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64, body []byte) error

// DetailPolicy describes which detail to fetch and how to apply its observation.
// A detail operation without a store function is fetched only as a dependency.
type DetailPolicy struct {
	Operation        string
	UpdateField      string
	ActivePredicate  string
	PendingPredicate string
	// PendingDate names a stored date expression. OrderBy can override the rolling refresh order.
	PendingDate, OrderBy        string
	MissingFields, MissingGuard string
	Dependencies                func([]byte) ([]Dependency, error)
	Children                    []string
	Store                       func(context.Context, Tx, string, int64, int64, []byte) error
	StoreChild                  ChildStore
	// EmptyOnNoContent applies only to an endpoint that uses HTTP 204 for an empty collection.
	EmptyOnNoContent bool
	Related          func(int64, []byte) ([]RelatedRead, error)
	StoreRelated     func(context.Context, Tx, string, int64, int64, RelatedRead, int64, []byte) error
	Refresh          DetailRefresh
}

// DetailOrder puts dates before missing dates and uses the ID to break ties.
func (p DetailPolicy) DetailOrder(rolling bool) string {
	order := "olist_id DESC"
	if p.PendingDate != "" {
		order = p.PendingDate + " DESC NULLS LAST," + order
	}
	if rolling {
		if p.OrderBy != "" {
			order = p.OrderBy
		}
		if p.ActivePredicate != "" {
			order = p.ActivePredicate + " DESC NULLS LAST," + order
		}
	}
	return order
}

// RelatedRead loads a response whose identity depends on a parent detail.
type RelatedRead struct {
	Operation string
	PathIDs   map[string]int64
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
	issueDate           = "issue_date"
	updatedAt           = "olist_updated_at"
	recordDate          = "date"
	createdAt           = "created_at"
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
	sellers                  = Resource{Name: "sellers", Label: "Sellers", Interval: 15 * time.Minute}
	deposits                 = Resource{Name: "deposits", Label: "Deposits", Interval: 15 * time.Minute}
	priceLists               = Resource{Name: "price_lists", Label: "Price lists", Interval: 15 * time.Minute}
	intermediaries           = Resource{Name: "intermediaries", Label: "Intermediaries", Interval: 15 * time.Minute}
	revenueExpenseCategories = Resource{Name: "revenue_expense_categories", Label: "Revenue and expense categories", Interval: 15 * time.Minute}
	orderItems               = Resource{Name: "order_items"}
)

const orderOriginPath = "origemPedido"

var registry []ResourceSpec

var standardDetailRefresh = DetailRefresh{Batch: detailSweepBatch, Interval: detailSweepInterval}

func init() {
	// Bind the storage methods after the resource identities are initialized.
	registry = []ResourceSpec{
		{
			Resource: Orders, typedFields: []typedField{
				{column: "order_number", cast: "bigint", detailPath: "numeroPedido"},
				{column: "status", cast: "bigint", detailPath: "situacao", enum: schemaProperties + "ObterPedidoModelResponse/properties/situacao"},
				{column: "origin", cast: "bigint", detailPath: orderOriginPath, enum: schemaProperties + "ListagemPedidoModelResponse/properties/" + orderOriginPath},
				{column: "total_value", cast: "numeric", detailPath: "valorTotalPedido", listPath: "valor"},
				{column: "created_at", detailPath: "data", listPath: "dataCriacao"},
				{column: "ecommerce_order_number", detailPath: "ecommerce,numeroPedidoEcommerce"},
			}, ListOperation: ListOrders, UpdateFilter: updateFilter, FormatUpdate: dateOnly,
			DecodePage: DecodeOrderPage, StorePage: StoreOrderPage, listReferencePaths: payloadListReferencePaths(orderListReferences...), MarkerOperation: GetOrderMarkers, StoreMarkers: StoreMarkers,
			Detail: DetailPolicy{Operation: GetOrder, ActivePredicate: "(status IN (0,3,4,7))", PendingPredicate: detailPending,
				PendingDate: createdAt, MissingFields: ",markers=CASE WHEN markers_revision>$4 THEN markers END", MissingGuard: " AND write_revision <= $4",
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
			Resource: Receivables, typedFields: append(financialTypedFields(schemaProperties+"ObterContaReceberResponseModel/properties/situacao"), typedField{column: "bank_number", detailPath: "numeroBanco"}), ListOperation: ReceivableAccount.ListOperation, UpdateFilter: updateFilter, FormatUpdate: FormatReceivableUpdate,
			DecodePage: ReceivableAccount.DecodePage, StorePage: ReceivableAccount.StorePage,
			MarkerOperation: ReceivableAccount.MarkerOperation, StoreMarkers: ReceivableAccount.StoreMarkers,
			Detail: DetailPolicy{Operation: ReceivableAccount.DetailOperation, ActivePredicate: financialActive, PendingPredicate: detailPending,
				PendingDate: issueDate, MissingFields: ",markers=CASE WHEN markers_revision>$4 THEN markers END", Dependencies: ReceivableAccount.Dependencies,
				Children: []string{ReceivableReceipts.Name}, Store: ReceivableAccount.StoreDetail, Refresh: standardDetailRefresh},
			Relations:          []ResourceRelation{financialListContact.ResourceRelation, {"revenue_expense_category_id", revenueExpenseCategories}, {ReceivableAccount.methodColumn, receivingMethods}},
			listReferencePaths: payloadListReferencePaths(financialListContact),
		},
		{
			Resource: Contacts, Reference: true, typedFields: contactsTypedFields,
			ListOperation: ListContacts, UpdateFilter: updateFilter, FormatUpdate: dateTime,
			DecodePage: DecodeContactProductPage, StorePage: Contacts.StoreReferencePage,
			Detail: DetailPolicy{Operation: GetContact, UpdateField: updateFilter, ActivePredicate: "(list_item->>'situacao' IN ('A','B'))", PendingPredicate: detailPending,
				PendingDate: updatedAt, OrderBy: referenceOrder, MissingFields: ",detail_loaded=false", Store: StoreContactDetail, Refresh: standardDetailRefresh},
			Relations: []ResourceRelation{{"seller_id", sellers}, {"price_list_id", priceLists}},
		},
		{
			Resource: Products, Reference: true, typedFields: []typedField{
				{column: "name", detailPath: "descricao"},
				{column: "sku", detailPath: "sku"},
				{column: "status", detailPath: "situacao", enum: schemaProperties + "ObterProdutoModelResponse/properties/situacao"},
				{column: "type", detailPath: "tipo", enum: schemaProperties + "ObterProdutoModelResponse/properties/tipo"},
				{column: "price", cast: "numeric", detailPath: "precos,preco"},
				{column: "brand", detailPath: "marca,nome", detailOnly: true},
			}, Collections: []Collection{
				{Child: productVariants, Column: "variants"},
				{Child: productAttachments, Column: "attachments"},
				{Child: productTags, Column: "tags"},
				{Child: productKitItems, Column: "kit_items"},
				{Child: productManufacturing, Column: "manufacturing"},
			}, ListOperation: ListProducts, UpdateFilter: "dataAlteracao", FormatUpdate: dateTime,
			DecodePage: DecodeContactProductPage, StorePage: Products.StoreReferencePage,
			Detail: DetailPolicy{Operation: GetProduct, ActivePredicate: "(list_item->>'situacao' = 'A')", PendingPredicate: detailPending,
				PendingDate: updatedAt, OrderBy: referenceOrder, MissingFields: ",detail_loaded=false", Store: storeProductDetail, Refresh: standardDetailRefresh,
				Children: []string{productCosts.Name, productChangeLogs.Name},
				Related:  productRelatedReads, StoreRelated: storeProductRelated},
			Relations: []ResourceRelation{{"brand_id", Brands}, {"product_category_id", ProductCategories}},
		},
		{
			Resource: Payables, typedFields: financialTypedFields(schemaProperties + "ObterContaPagarModelResponse/properties/situacao"), ListOperation: PayableAccount.ListOperation, DecodePage: PayableAccount.DecodePage, StorePage: PayableAccount.StorePage,
			MarkerOperation: PayableAccount.MarkerOperation, StoreMarkers: PayableAccount.StoreMarkers,
			Detail: DetailPolicy{Operation: PayableAccount.DetailOperation, ActivePredicate: financialActive, PendingPredicate: detailPending,
				PendingDate: issueDate, MissingFields: ",markers=CASE WHEN markers_revision>$4 THEN markers END",
				Dependencies: PayableAccount.Dependencies, Children: []string{PayableReceipts.Name}, Store: PayableAccount.StoreDetail,
				Refresh: DetailRefresh{Batch: detailSweepBatch, Interval: detailSweepInterval, InvalidateMarkers: true}},
			Relations:          []ResourceRelation{financialListContact.ResourceRelation, {"revenue_expense_category_id", revenueExpenseCategories}, {PayableAccount.methodColumn, paymentTypes}},
			listReferencePaths: payloadListReferencePaths(financialListContact),
		},
		{Resource: orderItems, Parent: Orders, Relations: []ResourceRelation{{"order_id", Orders}, {"product_id", Products}}},
		{Resource: sellers, Reference: true, ListOperation: "ListarVendedoresAction",
			DecodePage: decodeReferencePage, StorePage: sellers.storeStandaloneReferencePage},
		{Resource: deposits, Reference: true, ListOperation: "ListarDepositosAction", Unpaginated: true,
			DecodePage: deposits.decodeReferenceArray, StorePage: deposits.storeStandaloneReferencePage, Detail: DetailPolicy{Operation: "ObterDepositoAction"}},
	}
	registry = append(registry, groupFResources()...)
	registry = append(registry, groupCResources()...)
	registry = append(registry, groupMResources()...)
	registry = append(registry, parityGroupL()...)
	registry = append(registry, parityGroupK()...)
	registry = append(registry, parityGroupN()...)
	registry = append(registry, catalogueLookups()...)
	registry = append(registry, parityGroupB()...)
	registry = append(registry, contactParitySpecs()...)
	registry = append(registry, registryG()...)
	registry = append(registry, parityGroupO()...)
	registry = append(registry, parityGroupI()...)
	registry = append(registry, parityGroupE()...)
	registry = append(registry, parityGroupJ()...)
	registry = append(registry, parityGroupP()...)
}

var contactsTypedFields = []typedField{
	{column: "name", detailPath: "nome"},
	{column: "code", detailPath: "codigo"},
	{column: "trade_name", detailPath: "fantasia"},
	{column: "tax_id", detailPath: "cpfCnpj"},
	{column: "state_registration", detailPath: "inscricaoEstadual"},
	{column: "city_registration", detailPath: "inscricaoMunicipal", detailOnly: true},
	{column: "rg", detailPath: "rg"},
	{column: "status", detailPath: "situacao", enum: schemaProperties + "ContatoModel/properties/situacao"},
	{column: "person_type", detailPath: "tipoPessoa", enum: schemaProperties + "ContatoModel/properties/tipoPessoa"},
	{column: "crm_status", detailPath: "statusCrm", enum: schemaProperties + "ObterContatoModelResponse/properties/statusCrm"},
	{column: "email", detailPath: "email"},
	{column: "phone", detailPath: "telefone"},
	{column: "mobile_phone", detailPath: "celular"},
	{column: "additional_phone", detailPath: "telefoneAdicional", detailOnly: true},
	{column: "invoice_email", detailPath: "emailNfe", detailOnly: true},
	{column: "site", detailPath: "site", detailOnly: true},
	{column: "tax_regime", cast: "bigint", detailPath: "regimeTributario", detailOnly: true, enum: schemaProperties + "ContatoModel/properties/regimeTributario"},
	{column: "marital_status", cast: "bigint", detailPath: "estadoCivil", detailOnly: true, enum: schemaProperties + "ContatoModel/properties/estadoCivil"},
	{column: "sex", detailPath: "sexo", detailOnly: true, enum: schemaProperties + "ContatoModel/properties/sexo"},
	{column: "birth_date", cast: "date", detailPath: "dataNascimento", detailOnly: true},
	{column: "profession", detailPath: "profissao", detailOnly: true},
	{column: "nationality", detailPath: "naturalidade", detailOnly: true},
	{column: "father_name", detailPath: "nomePai", detailOnly: true},
	{column: "mother_name", detailPath: "nomeMae", detailOnly: true},
	{column: "father_cpf", detailPath: "cpfPai", detailOnly: true},
	{column: "mother_cpf", detailPath: "cpfMae", detailOnly: true},
	{column: "credit_limit", cast: "numeric", detailPath: "limiteCredito", detailOnly: true},
	{column: "notes", detailPath: "observacoes", detailOnly: true},
	{column: "contact_notes", detailPath: "observacoesDoContato", detailOnly: true},
	{column: "created_at", cast: "timestamptz", detailPath: "dataCriacao"},
	{column: "address", cast: "jsonb", detailPath: "endereco"},
	{column: "billing_address", cast: "jsonb", detailPath: "enderecoCobranca", detailOnly: true}}

func financialTypedFields(statusScope string) []typedField {
	return []typedField{
		{column: "status", detailPath: "situacao", enum: statusScope},
		{column: "issue_date", cast: "date", detailPath: "data"},
		{column: "due_date", cast: "date", detailPath: "dataVencimento"},
		{column: "document_number", detailPath: "numeroDocumento"},
		{column: "document_series", detailPath: "serieDocumento"},
		{column: "value", cast: "numeric", detailPath: "valor"},
		{column: "balance", cast: "numeric", detailPath: "saldo"},
		{column: "paid_amount", cast: "numeric", detailPath: "valorPago", detailOnly: true},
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

// Collection returns the declared owned collection that holds the rows of a child.
func (spec ResourceSpec) Collection(child Resource) (Collection, bool) {
	for _, collection := range spec.Collections {
		if collection.Child == child {
			return collection, true
		}
	}
	return Collection{}, false
}

// ParentColumn returns the column that names the parent of a child resource.
func (spec ResourceSpec) ParentColumn() (string, bool) {
	for _, relation := range spec.Relations {
		if spec.Parent.Name != "" && relation.Target == spec.Parent {
			return relation.Column, true
		}
	}
	return "", false
}

// TableName returns the unqualified English SQL table name.
func (r Resource) TableName() string { return r.Name }
