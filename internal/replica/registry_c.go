package replica

import (
	"context"
	"encoding/json"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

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
	financialStatus       = financialAccountStatusCodes.textField(typedField{column: "status", detailPath: "situacao", enum: schemaProperties + "ListagemContasFinanceirasResponseModel/properties/situacao", customEnum: true})
	userType              = userTypeCodes.field(typedField{column: "type", detailPath: "tipo", enum: schemaProperties + "UsuarioModelResponse/properties/tipo", customEnum: true})
	companyTaxRegime      = taxRegimeCodes.integerField(typedField{column: "tax_regime", detailPath: "regimeTributario", enum: schemaProperties + "ObterInfoContaModelResponse/properties/regimeTributario", customEnum: true})
	crmNextActionType     = crmActionDateTypeCodes.field(typedField{column: "next_action_type", detailPath: "proximaAcao,tipo", enum: schemaProperties + "CrmProximaAcaoModel/properties/tipo", customEnum: true, listOnly: true})
	crmCustomerPersonType = personTypeCodes.field(typedField{column: "customer_person_type", detailPath: "cliente,tipoPessoa", enum: schemaProperties + "CrmClienteResumoModel/properties/tipoPessoa", customEnum: true})
	crmCustomerStatus     = crmStatusCodes.field(typedField{column: "customer_crm_status", detailPath: "cliente,statusCrm", enum: schemaProperties + "CrmClienteResumoModel/properties/statusCrm", customEnum: true})
)

func groupCResource(table, label string, cadence Cadence) Resource {
	return Resource{Name: table, Label: label, Cadence: cadence}
}

func groupCResources() []ResourceSpec {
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
	}), typedField{column: "price", detailPath: "preco", cast: "numeric", money: true, generated: true})
	subjects := withDetail(crmSubjects, "ListarCrmAssuntosAction", "ObterCrmAssuntoAction", typedField{column: "subject", detailPath: "assunto", preferDetail: true})
	subjects.typedFields = append(subjects.typedFields, crmNextActionType, crmCustomerPersonType, crmCustomerStatus)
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
