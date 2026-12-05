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
	// Window marks a child list that the contract reads in a date range. The
	// route returns only the most recent records without one, so a row outside
	// the range can never be reconciled.
	Window *ChildWindow
}

// ChildWindow describes a child list that the contract reads in a date range.
// The sync reads the whole history from Start until one collection has
// completed, and the Recent range after that. Only a row inside the range that a
// complete collection covered can be retired.
type ChildWindow struct {
	StartParameter, EndParameter string
	// Marker names the parent columns that prove one whole-history collection:
	// <Marker>_checked_at and <Marker>_revision.
	Marker string
	// Start is the reviewed beginning of the history, as a calendar date.
	Start string
	// Recent is the range that a later observation reads again.
	Recent time.Duration
	// Margin is how many days the request reaches beyond the window on each
	// side. It makes every day of the window fully inside the request, because a
	// day on the request edge can be a partial answer (a time zone or a day edge),
	// so the window's own bounds are safe to retire. A day that only the margin
	// reaches is read and never retired.
	//
	// Limitation for V1: a sync that is late by more than Margin days can give a
	// movement at the window's lower edge only one missed observation, and the
	// row then stays in the replica. Nothing is lost; a retirement range that is
	// kept until two complete observations would remove this (issue 0102).
	Margin int
	// Store replaces the collection of one window with the bounds of the
	// observation: the request that was sent and the window it covers. A row is
	// retired only when its date is inside the window, bounds included, so a day
	// that only the margin reaches is read and never retired.
	Store func(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64, bounds WindowRange, body []byte) error
}

// WindowRange holds the bounds of one observation of a windowed collection: the
// request that was sent, which reaches Margin days past the window, and the
// window itself, whose boundary days are never retired.
type WindowRange struct {
	From, To             string
	RetireFrom, RetireTo string
}

// Range returns the window of one observation, in the business time zone: the
// history from Start, or the recent range.
func (w ChildWindow) Range(now time.Time, backfilled bool) (from, to string) {
	local := now.In(brasilia)
	from = w.Start
	if backfilled {
		from = local.Add(-w.Recent).Format(time.DateOnly)
	}
	return from, local.AddDate(0, 0, 1).Format(time.DateOnly)
}

// Request returns the range that one request carries: the window widened by
// Margin days on each side. A day on a window boundary is then strictly inside
// the request of this cycle and of the next ones, so a row on it still reaches
// its two missed observations before the window moves past the day. The widened
// range only fetches: the tombstone stays inside the window.
func (w ChildWindow) Request(now time.Time, backfilled bool) (from, to string) {
	from, to = w.Range(now, backfilled)
	if w.Margin <= 0 {
		return from, to
	}
	start, startErr := time.Parse(time.DateOnly, from)
	end, endErr := time.Parse(time.DateOnly, to)
	if startErr != nil || endErr != nil {
		return from, to
	}
	return start.AddDate(0, 0, -w.Margin).Format(time.DateOnly), end.AddDate(0, 0, w.Margin).Format(time.DateOnly)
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
	// Resource names the resource that the route reads. A refusal of the route
	// is recorded on its coverage.
	Resource string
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

var orderItemCollection = Collection{Child: orderItems, Column: "items"}

const orderOriginPath = "origemPedido"

var registry []ResourceSpec

var standardDetailRefresh = DetailRefresh{Batch: detailSweepBatch, Interval: detailSweepInterval}

func init() {
	// Bind the storage methods after the resource identities are initialized.
	registry = []ResourceSpec{
		{
			Resource: Orders, Collections: []Collection{orderItemCollection, markerCollection(orderMarkers), integratedPaymentCollection(orderIntegratedPayments)}, typedFields: []typedField{
				{column: "order_number", cast: "bigint", detailPath: "numeroPedido"},
				{column: "status", cast: "bigint", detailPath: "situacao", enum: schemaProperties + "ObterPedidoModelResponse/properties/situacao", lookup: orderStatusCodes.Table},
				{column: "origin", cast: "bigint", detailPath: orderOriginPath, enum: schemaProperties + "ListagemPedidoModelResponse/properties/" + orderOriginPath},
				{column: "total_value", cast: "numeric", detailPath: "valorTotalPedido", listPath: "valor", money: true},
				{column: "created_at", detailPath: "data", listPath: "dataCriacao", transform: orderCalendarDate},
				{column: "ecommerce_order_number", detailPath: "ecommerce,numeroPedidoEcommerce"},
			}, ListOperation: ListOrders, UpdateFilter: updateFilter, FormatUpdate: dateOnly,
			DecodePage: DecodeOrderPage, StorePage: StoreOrderPage, listReferencePaths: payloadListReferencePaths(orderListReferences...), MarkerOperation: GetOrderMarkers, StoreMarkers: StoreMarkers,
			Detail: DetailPolicy{Operation: GetOrder, ActivePredicate: "(status IN (0,3,4,7))", PendingPredicate: "(detail_pending OR items_pending)",
				PendingDate: createdAt, MissingFields: ",markers=CASE WHEN markers_revision>$4 THEN markers END,items_checked_at=NULL,items_revision=NULL,items_pending=false", MissingGuard: " AND write_revision <= $4",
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
				{column: "sku", detailPath: "sku", transform: skuKey},
				{column: "status", detailPath: "situacao", enum: schemaProperties + "ObterProdutoModelResponse/properties/situacao"},
				{column: "type", detailPath: "tipo", enum: schemaProperties + "ObterProdutoModelResponse/properties/tipo"},
				{column: "price", cast: "numeric", detailPath: "precos,preco", money: true},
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
			Relations: []ResourceRelation{{"brand_id", Brands}, {"product_category_id", ProductCategories}, {"parent_product_id", Products}},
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
		{Resource: orderItems, Parent: Orders, typedFields: append(orderItemFields, typedField{column: "line_total", money: true}), Relations: []ResourceRelation{{"order_id", Orders}, {"product_id", Products}}},
		{Resource: sellers, Reference: true, ListOperation: "ListarVendedoresAction",
			DecodePage: decodeReferencePage, StorePage: storeSellerPage, Relations: []ResourceRelation{sellerContact.ResourceRelation}},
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
	registry = append(registry, parityGroupH()...)
	registry = append(registry, parityGroupJ()...)
	registry = append(registry, parityGroupP()...)
	registry = append(registry, markerSpecs()...)
	registry = append(registry, integratedPaymentSpecs()...)
}

var contactsTypedFields = []typedField{
	{column: "name", detailPath: "nome"},
	{column: "code", detailPath: "codigo"},
	{column: "trade_name", detailPath: "fantasia"},
	{column: "tax_id_display", detailPath: "cpfCnpj"},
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
	{column: "credit_limit", cast: "numeric", detailPath: "limiteCredito", detailOnly: true, money: true},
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
		{column: "value", cast: "numeric", detailPath: "valor", money: true},
		{column: "balance", cast: "numeric", detailPath: "saldo", money: true},
		{column: "paid_amount", cast: "numeric", detailPath: "valorPago", detailOnly: true, money: true},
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

// ClearCollectionsSQL returns the assignments that end the observation of every
// owned collection of a row that a sweep tombstones. missed_scans is the value
// before the update, so a row that this sweep does not tombstone keeps its
// observation (D0079).
func (spec ResourceSpec) ClearCollectionsSQL() string {
	return spec.clearCollectionsSQL("missed_scans>=1")
}

func (spec ResourceSpec) clearCollectionsSQL(condition string) string {
	var assignments string
	for _, collection := range spec.Collections {
		for _, suffix := range []string{"checked_at", "revision"} {
			column := collection.ObservationColumn(suffix)
			assignments += "," + column + "=CASE WHEN " + condition + " THEN NULL ELSE " + column + " END"
		}
	}
	return assignments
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

// collectionNamed returns the declared owned collection of a relation name.
func (spec ResourceSpec) collectionNamed(column string) (Collection, bool) {
	for _, collection := range spec.Collections {
		if collection.Column == column {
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
