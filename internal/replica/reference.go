package replica

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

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

// catalogueLookups returns the registry entries of parity group A. The
// lists page like the other reference lists, except /meios-recebimento: the
// contract documents no pagination for it. Freight methods,
// transaction types and ecommerce channels have no route of their own, so a
// parent response fills them.
func lookupSpecs() []ResourceSpec {
	return []ResourceSpec{
		{Resource: contactTypes, Reference: true, ListOperation: ListContactTypes,
			DecodePage: decodeReferencePage, StorePage: contactTypes.storeStandaloneReferencePage,
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				contactProfileCodes.textField(typedField{column: "contact_profile", detailPath: "perfilContato", enum: schemaProperties + "ListarTiposDeContatosModelResponse/properties/perfilContato"}),
			}},
		{Resource: PaymentForms, Reference: true, ListOperation: ListReceivingForms,
			// A sweep reads both form lists. A form is missing only when both omit it.
			AlternateListOperation: ListPaymentForms, AlternateDetailOperation: GetPaymentForm,
			DecodePage: decodeReferencePage, StorePage: PaymentForms.storeStandaloneReferencePage,
			StoreAlternatePage: PaymentForms.storeAlternateReferencePage,
			Detail: DetailPolicy{Operation: GetReceivingForm, PendingPredicate: detailPending,
				MissingFields: ",detail_loaded=false", Store: PaymentForms.StoreReferenceDetail},
			mergeReferencePayloads: true,
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				formStatusCodes.textField(typedField{column: "status", detailPath: "situacao", enum: schemaProperties + "FormaRecebimentoModel/properties/situacao"}),
				paymentFormCodes.field(typedField{column: "payment_form_code", cast: "bigint", listPath: "forma", listOnly: true, clearWhenObserved: true}),
			}},
		{Resource: paymentChannels, Reference: true, ListOperation: ListPaymentChannels, Unpaginated: true,
			DecodePage: decodeReferenceItems, StorePage: storePaymentChannelPage,
			Collections: []Collection{{Child: paymentChannelFormCodes, Column: "form_codes"}},
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				paymentChannelTypeCodes.textField(typedField{column: "type", detailPath: "tipo", enum: schemaProperties + "MeioRecebimentoResponseModel/properties/tipo"}),
				paymentChannelStatusCodes.textField(typedField{column: "status", detailPath: "situacao", enum: schemaProperties + "MeioRecebimentoResponseModel/properties/situacao"}),
				paymentChannelBankCodes.textField(typedField{column: "bank_code", detailPath: "detalhes,banco", enum: schemaProperties + "MeioRecebimentoBancoDetalheResponseModel/properties/banco"}),
				paymentChannelGatewayCodes.field(typedField{column: "gateway_code", cast: "bigint", detailPath: "detalhes,gateway", enum: schemaProperties + "MeioRecebimentoGatewayDetalheResponseModel/properties/gateway"}),
				{column: "details_description", detailPath: "detalhes,descricao"},
			}},
		{Resource: paymentChannelFormCodes, Parent: paymentChannels,
			Relations:   []ResourceRelation{{"payment_channel_id", paymentChannels}},
			typedFields: []typedField{paymentFormCodes.field(typedField{column: "form_code", cast: "bigint"})}},
		{Resource: shippingMethods, Reference: true, ListOperation: ListShippingMethods,
			DecodePage: decodeReferencePage, StorePage: shippingMethods.storeStandaloneReferencePage,
			onReferenceDetail: storeFreightMethods,
			Detail: DetailPolicy{Operation: GetShippingMethod, PendingPredicate: detailPending,
				MissingFields: ",detail_loaded=false",
				Store:         shippingMethods.StoreReferenceDetail},
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				shippingMethodTypeCodes.textField(typedField{column: "type", detailPath: "tipo", enum: schemaProperties + "FormaEnvioModel/properties/tipo"}),
				formStatusCodes.textField(typedField{column: "status", detailPath: "situacao", enum: schemaProperties + "FormaEnvioModel/properties/situacao"}),
				{column: "logistics_gateway_id", cast: "bigint", detailPath: "gatewayLogistico,id"},
				{column: "logistics_gateway", detailPath: "gatewayLogistico,nome"},
			}},
		{Resource: freightMethods, Reference: true, Relations: []ResourceRelation{{"shipping_method_id", shippingMethods}},
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "code", detailPath: "codigo"},
				{column: "external_code", detailPath: "codigoExterno"},
				freightDeliveryTypeCodes.textField(typedField{column: "delivery_type", detailPath: "tipoEntrega", enum: schemaProperties + "FormaFreteModel/properties/tipoEntrega"}),
			}},
		{Resource: transactionTypes, Reference: true,
			typedFields: []typedField{{column: "name", detailPath: "nome"}}},
		{Resource: ecommerce, Reference: true,
			typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "sales_channel", detailPath: "canalVenda"},
			}},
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

func storePaymentChannelPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return paymentChannels.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, storePaymentChannelForms)
}

func storePaymentChannelForms(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var parentRevision int64
	err := tx.QueryRow(ctx, `SELECT revision FROM replica.payment_channels
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL AND list_revision=$3 AND list_item=$4`, account, id, revision, body).Scan(&parentRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	item, err := decodeObject(body, telemetry.NewCause("invalid payment channel"))
	if err != nil {
		return err
	}
	rows, observed, err := ownedRows(item["formas"], false)
	if err != nil || !observed {
		return err
	}
	for _, row := range rows {
		var quoted string
		text := string(row)
		if json.Unmarshal(row, &quoted) == nil && quoted != "" {
			text = quoted
		}
		if _, err := strconv.ParseInt(text, 10, 64); err != nil {
			return telemetry.NewCause("invalid payment channel form code")
		}
	}
	return paymentChannelFormCodes.replaceOrdinalRows(ctx, tx, account, id, parentRevision, revision, rows,
		authoritativeObservation, paymentChannelFormCodes.snapshotWriter(scalarRows))
}

// storeFreightMethods stores the freight methods that a shipping method detail
// lists. It runs as the onReferenceDetail of the shipping method, so a detail
// that lost the parent row changes no link, and a dependency load writes them
// too. The relation lives on the freight method: a shipping method lists many,
// so one key on the parent row cannot hold them. A freight method that leaves
// the list keeps its row and loses the link, because an order, an invoice or a
// quote can name it too.
func storeFreightMethods(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var f fields
	if json.Unmarshal(body, &f) != nil {
		return telemetry.NewCause("invalid shipping method detail")
	}
	listed, err := f.collection("formasFrete")
	if err != nil {
		return telemetry.NewCause("invalid shipping method freight list")
	}
	if !listed.Present() {
		// The detail does not carry the freight methods, so it cannot unlink one.
		return nil
	}
	row, err := currentRow(ctx, tx, shippingMethods, account, id, revision)
	if err != nil || row == 0 {
		return err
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
			account, freight, row, revision); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE `+freightMethods.Table()+`
 SET shipping_method_id=NULL WHERE account_id=$1 AND shipping_method_id=$2 AND olist_id <> ALL($3)`, account, row, ids)
	return err
}

var (
	financialAccounts = groupCResource("financial_accounts", "Financial accounts", cadenceReference)
	bankAccounts      = groupCResource("bank_accounts", "Bank accounts", cadenceReference)
	users             = groupCResource("users", "Users", cadenceReference)
	Services          = groupCResource("services", "Services", cadenceReference)
	companyDetails    = groupCResource("company_details", "Company details", cadenceReference)
	crmStages         = groupCResource("crm_stages", "CRM stages", cadenceReference)
	crmSubjects       = groupCResource("crm_subjects", "CRM subjects", cadenceDocuments)
)

var (
	financialStatus   = financialAccountStatusCodes.textField(typedField{column: "status", detailPath: "situacao", enum: schemaProperties + "ListagemContasFinanceirasResponseModel/properties/situacao", customEnum: true})
	userType          = userTypeCodes.field(typedField{column: "type", detailPath: "tipo", enum: schemaProperties + "UsuarioModelResponse/properties/tipo", customEnum: true})
	companyTaxRegime  = taxRegimeCodes.integerField(typedField{column: "tax_regime", detailPath: "regimeTributario", enum: schemaProperties + "ObterInfoContaModelResponse/properties/regimeTributario", customEnum: true})
	crmNextActionType = crmActionDateTypeCodes.field(typedField{column: "next_action_type", detailPath: "proximaAcao,tipo", enum: schemaProperties + "CrmProximaAcaoModel/properties/tipo", customEnum: true, listOnly: true})
)

func groupCResource(table, label string, cadence Cadence) Resource {
	return Resource{Name: table, Label: label, Cadence: cadence}
}

func accountSpecs() []ResourceSpec {
	list := func(r Resource, operation string) ResourceSpec {
		return ResourceSpec{Resource: r, Reference: true, ListOperation: operation,
			DecodePage: decodeReferencePage, StorePage: r.storeStandaloneReferencePage}
	}
	withDetail := func(r Resource, listOperation, detailOperation string, label typedField) ResourceSpec {
		spec := list(r, listOperation)
		spec.typedFields = []typedField{label}
		spec.Detail = DetailPolicy{
			Operation: detailOperation, PendingPredicate: detailPending,
			MissingFields: ",detail_loaded=false",
			Store:         r.StoreReferenceDetail,
		}
		return spec
	}
	financial := list(financialAccounts, "ListarContasFinanceirasAction")
	financial.typedFields = []typedField{descriptionWithEmbeddedName, financialStatus}
	financial.StorePage = financialAccounts.storeFinancialAccounts
	userList := list(users, "ListarUsuariosAction")
	userList.typedFields = []typedField{{column: "name", detailPath: "nome"}, userType}
	userList.StorePage = users.storeUsers
	stages := withDetail(crmStages, "ListarCrmEstagiosAction", "ObterCrmEstagioAction", descriptionWithEmbeddedName)
	stages.DecodePage = decodeCRMStagePage
	service := withDetail(Services, ListServices, GetService, typedField{column: "name", detailPath: "nome"})
	// A service that only an item names has the item description as its name.
	service.typedFields = []typedField{{column: "name", detailPath: "nome",
		transform: func(value string) string { return "COALESCE(" + value + ",r#>>'{descricao}')" }}}
	service.StorePage, service.Detail.Store = storeServicePage, storeServiceDetail
	service.typedFields = append(service.typedFields, serviceStatusCodes.field(typedField{
		column: "status", detailPath: "situacao",
		transform: func(value string) string { return "replica.service_status_code(" + value + ")" },
	}), typedField{column: "price_amount", detailPath: "preco", cast: "numeric", generated: true})
	subjects := withDetail(crmSubjects, "ListarCrmAssuntosAction", "ObterCrmAssuntoAction", typedField{column: "subject", detailPath: "assunto", preferDetail: true})
	subjects.typedFields = append(subjects.typedFields, crmNextActionType)
	subjects.StorePage, subjects.Detail.Store = storeCRMSubjectPage, storeCRMSubjectDetail
	subjects.Detail.PendingDate = "COALESCE(olist_updated_at, date::timestamp AT TIME ZONE 'America/Sao_Paulo')"
	subjects.Relations = []ResourceRelation{crmSubjectContact.ResourceRelation, crmSubjectStage.ResourceRelation}
	subjects.listReferencePaths = payloadListReferencePaths(crmSubjectContact, crmSubjectStage)
	bank := list(bankAccounts, "ListarContasBancariasAction")
	bank.typedFields = []typedField{descriptionWithEmbeddedName}
	categories := list(revenueExpenseCategories, "ListarCategoriasReceitaDespesaAction")
	categories.typedFields = []typedField{descriptionWithEmbeddedName}
	return []ResourceSpec{
		financial, bank, categories,
		withDetail(intermediaries, "ListarIntermediadoresAction", "ObterIntermediadorAction", typedField{column: "name", detailPath: "nome"}),
		userList, service,
		{Resource: companyDetails, Singleton: true, ListOperation: "ObterInfoContaAction", Unpaginated: true,
			DecodePage: decodeCompanyDetails, StorePage: storeCompanyDetails, typedFields: []typedField{companyTaxRegime}},
		stages, subjects,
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

func storeCompanyDetails(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return companyDetails.storeReferenceSweep(ctx, tx, account, page, revision, scan, companyDetailsID, storeCompanyTaxRegime)
}

const (
	schemaProperties  = "#/components/schemas/"
	causeCRMDate      = "invalid CRM date"
	causeCRMTimestamp = "invalid CRM timestamp"
)

func decodeCode(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var code string
	if err := json.Unmarshal(raw, &code); err != nil {
		var number int64
		if err := json.Unmarshal(raw, &number); err != nil {
			return nil, telemetry.WrapCause("invalid Olist enum type", err)
		}
		code = string(raw)
	}
	return &code, nil
}

func (field typedField) codeValue(item fields) (*string, error) {
	path := field.detailPath
	for {
		key, rest, nested := strings.Cut(path, ",")
		if !nested {
			value, err := decodeCode(item[key])
			if value != nil && strings.TrimSpace(*value) == "" {
				return nil, err
			}
			return value, err
		}
		item = item.nested(key)
		path = rest
	}
}

// enumObservation sets an enum of a list-only resource when the row holds this
// list observation.
func (r Resource) enumObservation(field typedField) referenceObservation {
	return func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
		_, err := tx.Exec(ctx, `UPDATE `+r.Table()+` SET `+field.column+`=`+payloadValue(field, field.detailPath)+`
 FROM (SELECT $4::jsonb AS r) observed
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND list_item=r`, account, id, revision, body)
		return err
	}
}

var (
	storeFinancialStatus  = financialAccounts.enumObservation(financialStatus)
	storeUserType         = users.enumObservation(userType)
	storeCompanyTaxRegime = companyDetails.enumObservation(companyTaxRegime)
)

func (r Resource) storeFinancialAccounts(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return r.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, storeFinancialStatus)
}

func (r Resource) storeUsers(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return r.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID, storeUserType)
}

var (
	intermediaries           = Resource{Name: "intermediaries", Label: "Intermediaries", Cadence: cadenceReference}
	revenueExpenseCategories = Resource{Name: "revenue_expense_categories", Label: "Revenue and expense categories", Cadence: cadenceReference}
)
