package replica

import (
	"slices"
	"strings"
)

// CodeLookup is the global table of one fixed upstream code domain. Each replica
// column of the domain has a foreign key to it. A migration seeds the table with
// the vocabulary that the column projections use.
type CodeLookup struct {
	// Table is the unqualified table name in the replica schema.
	Table string
	// scopes supply the codes and labels for this domain.
	scopes []string
}

// LookupCode is one reviewed row of a lookup table.
type LookupCode struct {
	Code, Slug, Label string
}

const (
	payableFormScope   = schemaProperties + "CriarContaPagarRequestModel/properties/formaPagamento"
	receivingFormScope = schemaProperties + "ListagemFormasRecebimentoResponseModel/properties/forma"
)

var (
	orderStatusCodes         = codeLookup("order_status_codes", schemaProperties+"ObterPedidoModelResponse/properties/situacao")
	invoiceStatusCodes       = codeLookup("invoice_status_codes", schemaProperties+"BaseNotaFiscalModel/properties/situacao")
	purchaseOrderStatusCodes = codeLookup("purchase_order_status_codes", purchaseOrderDetailStatusScope)
	serviceOrderStatusCodes  = codeLookup("service_order_status_codes", serviceOrderDetailStatusScope)
	pickingStatusCodes       = codeLookup("picking_status_codes", pickingDetailStatusScope)
	pickingCheckoutCodes     = codeLookup("picking_checkout_status_codes", pickingCheckoutScope)
	contactStatusCodes       = codeLookup("contact_status_codes", schemaProperties+"ContatoModel/properties/situacao")
	productStatusCodes       = codeLookup("product_status_codes", schemaProperties+"ObterProdutoModelResponse/properties/situacao")
	serviceStatusCodes       = codeLookup("service_status_codes", "query/ListarServicosAction/situacao")
	paymentFormCodes         = codeLookup("payment_form_codes", payableFormScope, receivingFormScope)
	paymentInstrumentCodes   = codeLookup("payment_instrument_codes", purchaseOrderMethodScope)
)

func codeLookup(table string, scopes ...string) CodeLookup {
	return CodeLookup{Table: table, scopes: scopes}
}

func (l CodeLookup) field(field typedField) typedField {
	field.lookup = l.Table
	if field.enum == "" {
		field.enum = l.scopes[0]
	}
	return field
}

// letterStatus is the status column that stores the upstream code itself. An
// empty value is no status and cannot own a lookup row.
func (l CodeLookup) letterStatus() typedField {
	return l.field(typedField{column: "status", detailPath: "situacao",
		transform: func(value string) string { return "NULLIF(" + value + ",'')" }})
}

// CodeLookups returns the lookup tables of the replica.
func CodeLookups() []CodeLookup {
	return []CodeLookup{
		orderStatusCodes, invoiceStatusCodes, purchaseOrderStatusCodes,
		serviceOrderStatusCodes, pickingStatusCodes, pickingCheckoutCodes,
		contactStatusCodes, productStatusCodes, serviceStatusCodes, paymentFormCodes, paymentInstrumentCodes,
	}
}

// Codes returns the reviewed rows of the lookup, ordered by code as text.
func (l CodeLookup) Codes() []LookupCode {
	var codes []LookupCode
	byCode := make(map[string]LookupCode)
	for _, scope := range l.scopes {
		for _, item := range scopeEnums(scope) {
			row := LookupCode{item.olist, item.slug, item.label}
			if previous, exists := byCode[row.Code]; exists {
				if previous != row {
					panic("conflicting lookup code: " + l.Table + " " + row.Code)
				}
				continue
			}
			byCode[row.Code] = row
			codes = append(codes, row)
		}
	}
	slices.SortFunc(codes, func(a, b LookupCode) int { return strings.Compare(a.Code, b.Code) })
	return codes
}

// CodeColumns maps each column that refers to a lookup table to that table.
func (r ResourceSpec) CodeColumns() map[string]string {
	columns := make(map[string]string)
	for _, field := range r.typedFields {
		if field.lookup != "" {
			columns[field.column] = field.lookup
		}
	}
	return columns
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
// row refers to it. Any other unreviewed value becomes NULL, and raw keeps it.
func codeSlug(lookup CodeLookup, field typedField) typedField {
	return enumSlugWithUnknown(lookup.field(field), func(value string) string {
		// The value is a bare operator chain, which || would otherwise split.
		return "CASE WHEN (" + value + ") ~ " + olistCodeRule + " THEN '" + unknownCodePrefix + "'||(" + value + ") END"
	})
}
