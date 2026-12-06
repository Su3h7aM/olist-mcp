package replica

import (
	"context"
	"encoding/json"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

var (
	orderMarkers   = Resource{Name: "order_markers"}
	invoiceMarkers = Resource{Name: "invoice_markers"}
)

const markerRelation = "markers"

// A marker's position is its key. Only some responses document a color.
func registerMarkerCollections() {
	description := typedField{column: "description", detailPath: "descricao"}
	color := typedField{column: "color", detailPath: "cor"}
	invoiceColor := color
	// The invoice route omits the color that its detail provides for the same label.
	invoiceColor.anchor = description.column
	for _, marker := range []struct {
		parent, child Resource
		key           string
		fields        []typedField
	}{
		{Orders, orderMarkers, "order_id", []typedField{description}},
		{invoices, invoiceMarkers, "invoice_id", []typedField{description, invoiceColor}},
		{quotes, Resource{Name: "quote_markers"}, "quote_id", []typedField{description, color}},
		{PurchaseOrders, Resource{Name: "purchase_order_markers"}, "purchase_order_id", []typedField{description}},
		{ServiceOrders, Resource{Name: "service_order_markers"}, "service_order_id", []typedField{description}},
		{Receivables, Resource{Name: "receivable_markers"}, "receivable_id", []typedField{description}},
		{Payables, Resource{Name: "payable_markers"}, "payable_id", []typedField{description}},
		{crmSubjects, Resource{Name: "crm_subject_markers"}, "crm_subject_id", []typedField{description, color}},
		{cashEntries, Resource{Name: "cash_entry_markers"}, "cash_entry_id", []typedField{description}},
	} {
		for i := range registry {
			if registry[i].Resource == marker.parent {
				registry[i].Collections = append(registry[i].Collections, Collection{Child: marker.child, Column: markerRelation})
				break
			}
		}
		registry = append(registry, ResourceSpec{Resource: marker.child, Parent: marker.parent,
			Relations: []ResourceRelation{{marker.key, marker.parent}}, typedFields: marker.fields})
	}
}

func (r Resource) storeMarkerRows(ctx context.Context, tx Tx, account string, id, parentRevision, revision int64, body json.RawMessage,
	source observationSource) error {
	rows, observed, err := ownedRows(body, false)
	if err != nil || !observed {
		return err
	}
	collection, ok := r.spec().collectionNamed(markerRelation)
	if !ok {
		return telemetry.NewCause("undeclared marker collection")
	}
	return collection.Child.replaceOrdinalRows(ctx, tx, account, id, parentRevision, revision, rows, source, collection.Child.snapshotWriter(0))
}
