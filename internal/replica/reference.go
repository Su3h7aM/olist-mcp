package replica

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Parity group A holds the catalogue lookups of docs/replica-parity.md
// section 4. They sit in tier 0 and 1: none of them references another
// replicated resource, except a freight method that belongs to a shipping
// method. Their resource name is the reviewed table name.
const (
	ListContactTypes    = "ListarTiposDeContatosAction"
	ListPaymentForms    = "ListarFormasPagamentoAction"
	GetPaymentForm      = "ObterFormaPagamentoAction"
	ListReceivingForms  = "ListarFormasRecebimentoAction"
	GetReceivingForm    = "ObterFormaRecebimentoAction"
	ListPaymentChannels = "ListarMeiosRecebimentoAction"
	ListShippingMethods = "ListarFormasEnvioAction"
	GetShippingMethod   = "ObterFormaEnvioAction"
)

var (
	contactTypes            = Resource{Name: "contact_types", Label: "Contact types", Cadence: cadenceReference}
	PaymentForms            = Resource{Name: "payment_forms", Label: "Payment forms", Cadence: cadenceReference}
	paymentChannels         = Resource{Name: "payment_channels", Label: "Payment channels", Cadence: cadenceReference}
	paymentChannelFormCodes = Resource{Name: "payment_channel_form_codes"}
	shippingMethods         = Resource{Name: "shipping_methods", Label: "Shipping methods", Cadence: cadenceReference}

	freightMethods   = Resource{Name: "freight_methods"}
	transactionTypes = Resource{Name: "transaction_types"}
	ecommerce        = Resource{Name: "ecommerce_channels"}
)

// lookupTables declares parity group A. The lists page like the other reference
// lists, except /meios-recebimento: the contract documents no pagination for it.
// Freight methods, transaction types and ecommerce channels have no route of
// their own, so a parent response fills them.
func lookupTables() []*Table {
	formStatus := func(schema string) typedField {
		return formStatusCodes.column("status", "situacao", schemaEnum(schema, "situacao"))
	}
	// A sweep reads both form lists. A form is missing only when both omit it.
	forms := &Table{Resource: PaymentForms, Reference: true, ListOperation: ListReceivingForms,
		AlternateListOperation: ListPaymentForms, AlternateDetailOperation: GetPaymentForm,
		Detail: referenceDetail(GetReceivingForm), mergeReferencePayloads: true,
		typedFields: columns(nameField, []typedField{
			formStatus("FormaRecebimentoModel"),
			paymentFormCodes.apply(typedField{column: "payment_form_code", cast: "bigint", listPath: "forma", listOnly: true, clearWhenObserved: true}),
		})}
	channelEnum := func(column, path string, lookup CodeLookup) typedField {
		return lookup.column(column, path)
	}
	shipping := &Table{Resource: shippingMethods, Reference: true, ListOperation: ListShippingMethods,
		Detail: referenceDetail(GetShippingMethod), onRecord: true, hook: storeFreightMethods,
		typedFields: columns(nameField,
			[]typedField{shippingMethodTypeCodes.column("type", "tipo"), formStatus("FormaEnvioModel")},
			integers("logistics_gateway_id:gatewayLogistico,id"), text("logistics_gateway:gatewayLogistico,nome"))}
	return []*Table{
		{Resource: contactTypes, Reference: true, ListOperation: ListContactTypes,
			typedFields: columns(nameField, one(contactProfileCodes.column("contact_profile", "perfilContato")))},
		forms,
		{Resource: paymentChannels, Reference: true, ListOperation: ListPaymentChannels, Unpaginated: true,
			DecodePage: decodeReferenceItems,
			Collections: []Collection{{Child: paymentChannelFormCodes, Column: "form_codes", path: "formas",
				strict: true, onList: true, whole: true, IDIsData: true, prepare: validFormCodes}},
			typedFields: columns(nameField, []typedField{
				channelEnum("type", "tipo", paymentChannelTypeCodes),
				channelEnum("status", "situacao", paymentChannelStatusCodes),
				channelEnum("bank_code", "detalhes,banco", paymentChannelBankCodes),
				channelEnum("gateway_code", "detalhes,gateway", paymentChannelGatewayCodes).cast64(),
			}, text("details_description:detalhes,descricao"))},
		{Resource: paymentChannelFormCodes, Key: KeyPosition, Parent: paymentChannels, rows: snapshotRows | scalarRows,
			Relations:   []ResourceRelation{rel("payment_channel_id", paymentChannels)},
			typedFields: []typedField{paymentFormCodes.apply(typedField{column: "form_code", cast: "bigint"})}},
		shipping,
		{Resource: freightMethods, Reference: true, Relations: []ResourceRelation{rel("shipping_method_id", shippingMethods)},
			typedFields: columns(nameField, text("code:codigo external_code:codigoExterno"),
				one(freightDeliveryTypeCodes.column("delivery_type", "tipoEntrega")))},
		{Resource: transactionTypes, Reference: true, typedFields: nameField},
		{Resource: ecommerce, Reference: true, typedFields: columns(nameField, text("sales_channel:canalVenda"))},
	}
}

// decodeReferenceItems reads the unpaginated `itens` response of
// /meios-recebimento. The contract documents no `paginacao` for it, and the
// decoder ignores one if the live response carries it.
func decodeReferenceItems(body []byte, _, offset int64) (ListPage, error) {
	var page ListPage
	if offset != 0 {
		return page, telemetry.NewCause("invalid unpaginated list")
	}
	items, total, err := objectItems(paymentChannels.Name, body)
	if err != nil {
		return page, err
	}
	page.Items, page.Page.Total = items, total
	return page, validateListIDs(items, referenceListID)
}

func validFormCodes(rows []json.RawMessage) ([]json.RawMessage, error) {
	for _, row := range rows {
		var quoted string
		text := string(row)
		if json.Unmarshal(row, &quoted) == nil && quoted != "" {
			text = quoted
		}
		if _, err := strconv.ParseInt(text, 10, 64); err != nil {
			return nil, telemetry.NewCause("invalid payment channel form code")
		}
	}
	return rows, nil
}

// storeFreightMethods stores the freight methods that a shipping method detail
// lists. It is the hook of the shipping method, so a detail
// that lost the parent row changes no link, and a dependency load writes them
// too. The relation lives on the freight method: a shipping method lists many,
// so one key on the parent row cannot hold them. A freight method that leaves
// the list keeps its row and loses the link, because an order, an invoice or a
// quote can name it too.
func storeFreightMethods(ctx context.Context, tx Tx, r record) error {
	account, revision := r.account, r.revision
	listed, err := r.item.collection("formasFrete")
	if err != nil {
		return telemetry.NewCause("invalid shipping method freight list")
	}
	if !listed.Present() {
		// The detail does not carry the freight methods, so it cannot unlink one.
		return nil
	}
	ids := make([]int64, 0, len(listed.Rows()))
	for _, item := range listed.Rows() {
		value, err := olistReference(item)
		if err != nil || value.ID() <= 0 {
			return telemetry.NewCause("invalid freight method")
		}
		freight := value.ID()
		ids = append(ids, freight)
		if _, err := StoreReference(ctx, tx, account, freightMethods.Name, revision, value, true); err != nil {
			return err
		}
		// Only a shipping method detail loads a freight method. A newer one owns
		// the link, also when it came from another shipping method. A newer
		// embedded summary names no shipping method, so it does not fence.
		if _, err := tx.Exec(ctx, `UPDATE `+freightMethods.Table()+`
 SET shipping_method_id=$3 WHERE account_id=$1 AND olist_id=$2 AND (NOT detail_loaded OR revision<=$4)`,
			account, freight, r.row, revision); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE `+freightMethods.Table()+`
 SET shipping_method_id=NULL WHERE account_id=$1 AND shipping_method_id=$2 AND olist_id <> ALL($3)`, account, r.row, ids)
	return err
}

var (
	financialAccounts = Resource{Name: "financial_accounts", Label: "Financial accounts", Cadence: cadenceReference}
	bankAccounts      = Resource{Name: "bank_accounts", Label: "Bank accounts", Cadence: cadenceReference}
	users             = Resource{Name: "users", Label: "Users", Cadence: cadenceReference}
	Services          = Resource{Name: "services", Label: "Services", Cadence: cadenceReference}
	companyDetails    = Resource{Name: "company_details", Label: "Company details", Cadence: cadenceReference}
	crmStages         = Resource{Name: "crm_stages", Label: "CRM stages", Cadence: cadenceReference}
	crmSubjects       = Resource{Name: "crm_subjects", Label: "CRM subjects", Cadence: cadenceDocuments}

	intermediaries           = Resource{Name: "intermediaries", Label: "Intermediaries", Cadence: cadenceReference}
	revenueExpenseCategories = Resource{Name: "revenue_expense_categories", Label: "Revenue and expense categories", Cadence: cadenceReference}
)

func crmNextActionType() typedField {
	return crmActionDateTypeCodes.column("next_action_type", "proximaAcao,tipo", schemaEnum("CrmProximaAcaoModel", "tipo")).written(customHook).onList()
}

func accountTables() []*Table {
	list := func(r Resource, operation string, fields ...typedField) *Table {
		return &Table{Resource: r, Reference: true, ListOperation: operation, typedFields: fields}
	}
	withDetail := func(r Resource, listOperation, detailOperation string, fields ...typedField) *Table {
		t := list(r, listOperation, fields...)
		t.Detail = referenceDetail(detailOperation)
		return t
	}
	financialStatus := financialAccountStatusCodes.column("status", "situacao").written(customAlways)
	// A service that only an item names has the item description as its name.
	service := withDetail(Services, ListServices, GetService,
		typedField{column: "name", detailPath: "nome", transform: func(value string) string { return "COALESCE(" + value + ",r#>>'{descricao}')" }},
		serviceStatusCodes.apply(typedField{column: "status", detailPath: "situacao",
			transform: func(value string) string { return "replica.service_status_code(" + value + ")" }}),
		typedField{column: "price_amount", detailPath: "preco", cast: "numeric", generated: true})
	// The services list establishes that its records are services.
	service.swept = func(ctx context.Context, tx Tx, r record) error { return moveToService(ctx, tx, r.account, r.id) }
	service.Detail.Store = storeServiceDetail
	company := list(companyDetails, "ObterInfoContaAction",
		taxRegimeCodes.integer("tax_regime", "regimeTributario", schemaEnum("ObterInfoContaModelResponse", "regimeTributario")).written(customAlways))
	company.Reference = false
	company.Key, company.Unpaginated, company.DecodePage, company.identify = KeySingleton, true, decodeCompanyDetails, companyDetailsID
	stages := withDetail(crmStages, "ListarCrmEstagiosAction", "ObterCrmEstagioAction", descriptionWithEmbeddedName)
	stages.DecodePage = decodeCRMStagePage
	subjects := withDetail(crmSubjects, "ListarCrmAssuntosAction", "ObterCrmAssuntoAction",
		typedField{column: "subject", detailPath: "assunto", preferDetail: true}, crmNextActionType())
	subjects.held, subjects.swept, subjects.hook = holdNone, storeCRMSubjectList, storeCRMSubjectDates
	subjects.Detail.Store = subjects.storeStage
	subjects.Detail.PendingDate = "COALESCE(olist_updated_at, date::timestamp AT TIME ZONE 'America/Sao_Paulo')"
	subjects.Relations = []ResourceRelation{ref("contact_id", Contacts, "cliente"), ref("crm_stage_id", crmStages, "estagio")}
	subjects.MarkerOperation, subjects.StoreMarkers = ListCRMMarkers, crmSubjects.markerRoute(markersAfterList)
	return []*Table{
		list(financialAccounts, "ListarContasFinanceirasAction", descriptionWithEmbeddedName, financialStatus),
		list(bankAccounts, "ListarContasBancariasAction", descriptionWithEmbeddedName),
		list(revenueExpenseCategories, "ListarCategoriasReceitaDespesaAction", descriptionWithEmbeddedName),
		withDetail(intermediaries, "ListarIntermediadoresAction", "ObterIntermediadorAction", nameField...),
		list(users, "ListarUsuariosAction", append(nameField[:1:1], userTypeCodes.column("type", "tipo").written(customAlways))...),
		service, company, stages, subjects,
	}
}

func decodeCRMStagePage(body []byte, limit, offset int64) (ListPage, error) {
	var page ListPage
	if err := json.Unmarshal(body, &page.Items); err != nil {
		return decodeReferencePage(body, limit, offset)
	}
	if page.Items == nil || int64(len(page.Items)) > limit {
		return ListPage{}, telemetry.NewCause("invalid CRM stage array page")
	}
	page.Page.Limit, page.Page.Offset = limit, offset
	page.Page.Total = offset + int64(len(page.Items))
	page.TotalUnknown = int64(len(page.Items)) == limit
	return page, validateListIDs(page.Items, referenceListID)
}

// The endpoint gives no Olist identifier. Reserve one key within each account.
func companyDetailsID(body []byte) (int64, error) {
	if _, err := decodeObject(body, telemetry.NewCause("invalid company details")); err != nil {
		return 0, err
	}
	return 1, nil
}

func decodeCompanyDetails(body []byte, _, offset int64) (ListPage, error) {
	if offset != 0 {
		return ListPage{}, telemetry.NewCause("invalid company details offset")
	}
	if _, err := companyDetailsID(body); err != nil {
		return ListPage{}, err
	}
	page := ListPage{Items: []json.RawMessage{body}}
	page.Page.Total = 1
	return page, nil
}

const schemaProperties = "#/components/schemas/"

// Parity group J holds price lists with their exceptions and the installments
// of an order. Exceptions and installments have no Olist identity: the position
// in the parent is the key (D0069, D0073).
const (
	ListPriceLists = "ListarListasDePrecosAction"
	GetPriceList   = "ObterListaDePrecosAction"
)

var (
	priceLists          = Resource{Name: "price_lists", Label: "Price lists", Cadence: cadenceReference}
	priceListExceptions = Resource{Name: "price_list_exceptions"}
)

// priceListFields accepts keys that the contract does not document: Olist adds
// fields, and the stored JSON keeps them.
var priceListFields = identifier(telemetry.NewCause("invalid price list identity"))

// priceListDependencies finds the products that the exceptions of a price list
// name, so the sync loads their details first. The contract pins excecoes as one
// object, but the live detail returns an array of them (0109 rule 4).
func priceListDependencies(body []byte) ([]Dependency, error) {
	item, _, err := priceListFields(body)
	if err != nil {
		return nil, err
	}
	rows, err := item.collection("excecoes")
	if err != nil {
		return nil, telemetry.NewCause("invalid price list exceptions")
	}
	var deps dependencySet
	for _, row := range rows.Rows() {
		var entry fields
		if json.Unmarshal(row, &entry) != nil {
			return nil, telemetry.NewCause("invalid price list exception")
		}
		if _, err := olistReference(entry["idProduto"]); err != nil {
			return nil, err
		}
		deps.add(Products.Name, entry["idProduto"])
	}
	return deps.list, nil
}

func priceListTables() []*Table {
	prices := referenceDetail(GetPriceList)
	prices.Dependencies = priceListDependencies
	return []*Table{
		{Resource: priceLists, Reference: true, ListOperation: ListPriceLists, DecodePage: pageDecoder(priceListFields),
			typedFields: columns(one(descriptionWithEmbeddedName), numeric("markup_discount_percentage:acrescimoDesconto")),
			// A list first loaded through an order detail gets its exceptions too.
			Collections: []Collection{{Child: priceListExceptions, path: "excecoes"}}, Detail: prices, onRecord: true},
		{Resource: priceListExceptions, Key: KeyPosition, Parent: priceLists,
			typedFields: numeric("price_amount:preco promotional_price_amount:precoPromocional"),
			Relations:   relations(rel("price_list_id", priceLists), catalogueRefs("idProduto"))},
		{Resource: orderInstallments, Key: KeyPosition, Parent: Orders, rows: unscopedKey,
			typedFields: columns(integers("days:dias"), dates("date:data"), numeric("amount:valor"),
				text("notes:observacoes external_id:transacao,idExterno external_payment_id:transacao,idPagamentoExterno")),
			Relations: []ResourceRelation{rel("order_id", Orders),
				detailRef("payment_form_id", PaymentForms, "formaRecebimento"), detailRef("payment_channel_id", paymentChannels, "meioPagamento")}},
	}
}
