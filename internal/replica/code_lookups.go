package replica

import (
	"slices"
	"strconv"
)

// CodeLookup is the global table of one fixed upstream code domain. Each replica
// column of the domain has a foreign key to it. A migration seeds the table with
// the vocabulary that the column projections use.
type CodeLookup struct {
	// Table is the unqualified table name in the replica schema.
	Table string
	// scope is the contract scope that supplies the codes and labels.
	scope string
}

// LookupCode is one reviewed row of a lookup table.
type LookupCode struct {
	Code        int64
	Slug, Label string
}

var (
	orderStatusCodes         = CodeLookup{"order_status_codes", schemaProperties + "ObterPedidoModelResponse/properties/situacao"}
	invoiceStatusCodes       = CodeLookup{"invoice_status_codes", schemaProperties + "BaseNotaFiscalModel/properties/situacao"}
	purchaseOrderStatusCodes = CodeLookup{"purchase_order_status_codes", purchaseOrderDetailStatusScope}
	serviceOrderStatusCodes  = CodeLookup{"service_order_status_codes", serviceOrderDetailStatusScope}
	pickingStatusCodes       = CodeLookup{"picking_status_codes", pickingDetailStatusScope}
	pickingCheckoutCodes     = CodeLookup{"picking_checkout_status_codes", pickingCheckoutScope}
)

// CodeLookups returns the lookup tables of the replica.
func CodeLookups() []CodeLookup {
	return []CodeLookup{
		orderStatusCodes, invoiceStatusCodes, purchaseOrderStatusCodes,
		serviceOrderStatusCodes, pickingStatusCodes, pickingCheckoutCodes,
	}
}

// Codes returns the reviewed rows of the lookup in code order.
func (l CodeLookup) Codes() []LookupCode {
	var codes []LookupCode
	for _, item := range scopeEnums(l.scope) {
		code, err := strconv.ParseInt(item.olist, 10, 64)
		if err != nil {
			panic("lookup code is not an integer: " + l.scope + " " + item.olist)
		}
		codes = append(codes, LookupCode{code, item.slug, item.label})
	}
	slices.SortFunc(codes, func(a, b LookupCode) int { return int(a.Code - b.Code) })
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
	field.lookup = lookup.Table
	return enumSlugWithUnknown(field, func(value string) string {
		// The value is a bare operator chain, which || would otherwise split.
		return "CASE WHEN (" + value + ") ~ " + olistCodeRule + " THEN '" + unknownCodePrefix + "'||(" + value + ") END"
	})
}
