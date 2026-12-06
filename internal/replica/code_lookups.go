package replica

import "slices"

// CodeLookup is the global table of one fixed upstream code domain. Each replica
// column of the domain has a foreign key to it. A migration seeds the table with
// codes of the contract enums that the column projections use.
type CodeLookup struct {
	// Table is the unqualified table name in the replica schema.
	Table string
	// scopes name the contract enums whose codes this domain holds.
	scopes []string
}

const (
	payableFormScope   = schemaProperties + "CriarContaPagarRequestModel/properties/formaPagamento"
	receivingFormScope = schemaProperties + "ListagemFormasRecebimentoResponseModel/properties/forma"
)

var (
	orderStatusCodes             = codeLookup("order_status_codes", schemaEnum("ObterPedidoModelResponse", "situacao"))
	invoiceStatusCodes           = codeLookup("invoice_status_codes", schemaEnum("BaseNotaFiscalModel", "situacao"))
	purchaseOrderStatusCodes     = codeLookup("purchase_order_status_codes", purchaseOrderDetailStatusScope)
	serviceOrderStatusCodes      = codeLookup("service_order_status_codes", serviceOrderDetailStatusScope)
	pickingStatusCodes           = codeLookup("picking_status_codes", pickingDetailStatusScope)
	pickingCheckoutCodes         = codeLookup("picking_checkout_status_codes", pickingCheckoutScope)
	contactStatusCodes           = codeLookup("contact_status_codes", schemaEnum("ContatoModel", "situacao"), sellerStatusScope)
	productStatusCodes           = codeLookup("product_status_codes", schemaEnum("ObterProdutoModelResponse", "situacao"))
	serviceStatusCodes           = codeLookup("service_status_codes", "query/ListarServicosAction/situacao")
	paymentFormCodes             = codeLookup("payment_form_codes", payableFormScope, receivingFormScope)
	paymentInstrumentCodes       = codeLookup("payment_instrument_codes", purchaseOrderMethodScope)
	personTypeCodes              = codeLookup("person_type_codes", schemaEnum("ContatoModel", "tipoPessoa"), schemaEnum("BaseContatoModel", "tipoPessoa"), schemaEnum("CrmClienteResumoModel", "tipoPessoa"))
	crmStatusCodes               = codeLookup("crm_status_codes", schemaEnum("ObterContatoModelResponse", "statusCrm"), schemaEnum("CrmClienteResumoModel", "statusCrm"))
	taxRegimeCodes               = codeLookup("tax_regime_codes", schemaEnum("ContatoModel", "regimeTributario"), schemaEnum("ObterNotaFiscalModelResponse", "regimeTributario"), schemaEnum("ObterInfoContaModelResponse", "regimeTributario"))
	maritalStatusCodes           = codeLookup("marital_status_codes", schemaEnum("ContatoModel", "estadoCivil"))
	sexCodes                     = codeLookup("sex_codes", schemaEnum("ContatoModel", "sexo"))
	contactProfileCodes          = codeLookup("contact_profile_codes", schemaEnum("ListarTiposDeContatosModelResponse", "perfilContato"))
	productTypeCodes             = codeLookup("product_type_codes", schemaEnum("ObterProdutoModelResponse", "tipo"))
	itemTypeCodes                = codeLookup("item_type_codes", schemaEnum("ObterItemNotaFiscalModelResponse", "tipo"))
	financialDocumentStatusCodes = codeLookup("financial_document_status_codes", schemaEnum("ObterContaReceberResponseModel", "situacao"), schemaEnum("ObterContaPagarModelResponse", "situacao"))
	financialAccountStatusCodes  = codeLookup("financial_account_status_codes", schemaEnum("ListagemContasFinanceirasResponseModel", "situacao"))
	cashEntryTypeCodes           = codeLookup("cash_entry_type_codes", schemaEnum("ObterLancamentoCaixaResponseModel", "tipo"), schemaEnum("ListagemLancamentosCaixaResponseModel", "tipo"), schemaEnum("MovimentacaoExtratoBancarioResponseModel", "tipo"))
	bankMovementStatusCodes      = codeLookup("bank_movement_status_codes", schemaEnum("MovimentacaoExtratoBancarioResponseModel", "situacao"))
	formStatusCodes              = codeLookup("form_status_codes", schemaEnum("FormaRecebimentoModel", "situacao"), schemaEnum("FormaPagamentoModel", "situacao"), schemaEnum("FormaEnvioModel", "situacao"))
	paymentChannelTypeCodes      = codeLookup("payment_channel_type_codes", schemaEnum("MeioRecebimentoResponseModel", "tipo"))
	paymentChannelStatusCodes    = codeLookup("payment_channel_status_codes", schemaEnum("MeioRecebimentoResponseModel", "situacao"))
	paymentChannelBankCodes      = codeLookup("payment_channel_bank_codes", schemaEnum("MeioRecebimentoBancoDetalheResponseModel", "banco"))
	paymentChannelGatewayCodes   = codeLookup("payment_channel_gateway_codes", schemaEnum("MeioRecebimentoGatewayDetalheResponseModel", "gateway"))
	orderOriginCodes             = codeLookup("order_origin_codes", schemaEnum("ListagemPedidoModelResponse", "origemPedido"))
	invoiceTypeCodes             = codeLookup("invoice_type_codes", schemaEnum("BaseNotaFiscalModel", "tipo"))
	invoicePurposeCodes          = codeLookup("invoice_purpose_codes", schemaEnum("ObterNotaFiscalModelResponse", "finalidade"))
	invoiceOriginTypeCodes       = codeLookup("invoice_origin_type_codes", invoiceOriginScope)
	quoteStatusCodes             = codeLookup("quote_status_codes", quoteStatusScope)
	freightPayerCodes            = codeLookup("freight_payer_codes", schemaEnum("TransportadorResponseModel", "fretePorConta"), schemaEnum("ObterOrdemCompraModelResponse", "fretePorConta"))
	shippingMethodTypeCodes      = codeLookup("shipping_method_type_codes", schemaEnum("FormaEnvioModel", "tipo"))
	freightDeliveryTypeCodes     = codeLookup("freight_delivery_type_codes", schemaEnum("FormaFreteModel", "tipoEntrega"))
	packagingTypeCodes           = codeLookup("packaging_type_codes", packagingTypeScope)
	stockMovementTypeCodes       = codeLookup("stock_movement_type_codes", stockMovementTypeScope)
	userTypeCodes                = codeLookup("user_type_codes", schemaEnum("UsuarioModelResponse", "tipo"))
	crmActionDateTypeCodes       = codeLookup("crm_action_date_type_codes", crmActionDetailType, crmActionListType, schemaEnum("CrmProximaAcaoModel", "tipo"))
)

func codeLookup(table string, scopes ...string) CodeLookup {
	return CodeLookup{Table: table, scopes: scopes}
}

// column declares a column of the domain. The scope is its contract enum, or the
// first one of the domain.
func (l CodeLookup) column(column, path string, scope ...string) typedField {
	return l.apply(typedField{column: column, detailPath: path, enum: append(scope, l.scopes[0])[0]})
}

func (l CodeLookup) apply(field typedField) typedField {
	field.lookup = l.Table
	if field.enum == "" {
		field.enum = l.scopes[0]
	}
	if l.Table == "freight_payer_codes" {
		field.transform = func(value string) string { return "replica.freight_payer_code(" + value + ")" }
	}
	return field
}

// integer keeps a canonical numeric code even when the vocabulary has no label yet.
func (l CodeLookup) integer(column, path string, scope ...string) typedField {
	field := l.column(column, path, scope...)
	field.transform = func(value string) string {
		return "(CASE WHEN (" + value + ") ~ '^(0|-?[1-9][0-9]*)$' AND pg_input_is_valid(" + value + ",'bigint') THEN " + value + " END)::bigint"
	}
	return field
}

// letterStatus is the status column that stores the upstream code itself. An
// empty value is no status and cannot own a lookup row.
func (l CodeLookup) letterStatus() typedField { return l.column("status", "situacao") }

// CodeLookups returns the lookup tables of the replica.
func CodeLookups() []CodeLookup {
	return []CodeLookup{
		orderStatusCodes, invoiceStatusCodes, purchaseOrderStatusCodes, serviceOrderStatusCodes, pickingStatusCodes,
		pickingCheckoutCodes, contactStatusCodes, productStatusCodes, serviceStatusCodes, paymentFormCodes,
		paymentInstrumentCodes, personTypeCodes, crmStatusCodes, taxRegimeCodes, maritalStatusCodes, sexCodes,
		contactProfileCodes, productTypeCodes, itemTypeCodes, financialDocumentStatusCodes,
		financialAccountStatusCodes, cashEntryTypeCodes, bankMovementStatusCodes, formStatusCodes,
		paymentChannelTypeCodes, paymentChannelStatusCodes, paymentChannelBankCodes, paymentChannelGatewayCodes,
		orderOriginCodes, invoiceTypeCodes, invoicePurposeCodes, invoiceOriginTypeCodes, quoteStatusCodes,
		freightPayerCodes, shippingMethodTypeCodes, freightDeliveryTypeCodes, packagingTypeCodes,
		stockMovementTypeCodes, userTypeCodes, crmActionDateTypeCodes,
	}
}

const (
	// unknownCodePrefix starts the slug of an unreviewed code. The database
	// function replica.record_code reads the same prefix.
	unknownCodePrefix = "unknown_"
	// olistCodeRule matches an integer code in its canonical form. Another
	// spelling of a number cannot own a lookup row.
	olistCodeRule = "'^(0|-?[1-9][0-9]{0,17})$'"
)

// codeSlug projects a column that stores the slug of a lookup row. An unreviewed
// integer code gets a slug that replica.record_code adds to the lookup before the
// row refers to it. Any other unreviewed value becomes NULL, and the stored JSON keeps it.
func codeSlug(lookup CodeLookup, field typedField) typedField {
	field.transform = func(value string) string {
		// The value is a bare operator chain, which || would otherwise split.
		return "CASE WHEN (" + value + ") ~ " + olistCodeRule + " THEN COALESCE((SELECT slug FROM replica." + lookup.Table +
			" WHERE code=(" + value + ")::bigint),'" + unknownCodePrefix + "'||(" + value + ")) END"
	}
	return lookup.apply(field)
}

// CodeLookupScopes maps each lookup table to the contract enum scopes whose
// codes it must hold: its own scopes and those of the columns that refer to it.
func CodeLookupScopes() map[string][]string {
	scopes := make(map[string][]string)
	add := func(table, scope string) {
		if scope != "" && !slices.Contains(scopes[table], scope) {
			scopes[table] = append(scopes[table], scope)
		}
	}
	for _, lookup := range CodeLookups() {
		for _, scope := range lookup.scopes {
			add(lookup.Table, scope)
		}
	}
	for _, spec := range registry {
		for _, field := range spec.typedFields {
			if field.lookup != "" {
				add(field.lookup, field.enum)
				add(field.lookup, field.listEnum)
			}
		}
	}
	return scopes
}
