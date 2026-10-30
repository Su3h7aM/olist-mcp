package replicaread

import (
	"context"
	"fmt"
	"strconv"
)

// These independently synced internal targets have account-scoped integer IDs.
// FetchRecord has no route for them; their group owners register projections.
var internalTargets = map[string]string{
	"revenue_expense_categories": "revenue_expense_categories",
	"payment_methods":            "payment_methods",
	"receipt_methods":            "receipt_methods",
	"financial_accounts":         "financial_accounts",
	"shipping_methods":           "shipping_methods",
	"intermediaries":             "intermediaries",
	"price_lists":                "price_lists",
	"purchase_order":             "purchase_order",
	"brands":                     "brands",
	"payment_means":              "payment_means",
	"contact_types":              "contact_types",
	"operation_natures":          "operation_natures",
	"sellers":                    "sellers",
	"freight_methods":            "freight_methods",
	"sales_channels":             "sales_channels",
}

// internalReference does not fetch: the gateway has no internal target routes.
// purchase_order_item has no standalone ID, so cannot be resolved by ID.
func (reader *Reader) internalReference(ctx context.Context, account, target, id string) (expansionResult, bool) {
	if target == "purchase_order_item" {
		return expansionResult{}, true
	}
	table, known := internalTargets[target]
	if !known {
		return expansionResult{}, false
	}
	p, registered := projections[target]
	if !registered {
		return expansionResult{}, true
	}
	value, err := strconv.ParseInt(id, 10, 64)
	if err != nil || reader == nil || reader.database == nil {
		return expansionResult{}, true
	}
	record, found, err := queryOneRow(ctx, reader.database, fmt.Sprintf("SELECT * FROM %s WHERE account_id = ? AND id = ? AND is_stub = 0", table), account, value)
	if err != nil || !found {
		return expansionResult{}, true
	}
	fields, err := projectFields(ctx, reader, account, p, true, record)
	return expansionResult{fields: fields, found: err == nil}, true
}
