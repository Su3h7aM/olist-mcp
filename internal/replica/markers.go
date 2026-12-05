package replica

import (
	"context"
	"encoding/json"
)

// The contract gives a marker no Olist identity. The position in the parent is
// the key, and the label is not a lookup key.
var (
	orderMarkers   = Resource{Name: "order_markers"}
	invoiceMarkers = Resource{Name: "invoice_markers"}
)

// markerRelation is the reviewed relation name of every marker collection. Its
// revision column is the markers_revision that already fences the markers
// payload of the parent.
const markerRelation = "markers"

var markerDescription = typedField{column: "description", detailPath: "descricao"}

func markerCollection(child Resource) Collection {
	return Collection{Child: child, Column: markerRelation}
}

func markerSpecs() []ResourceSpec {
	return []ResourceSpec{
		{Resource: orderMarkers, Parent: Orders, Relations: []ResourceRelation{{"order_id", Orders}},
			typedFields: []typedField{markerDescription}},
		// Only the invoice detail documents the color. The marker route of the
		// same invoice omits it, so the color stays with its label.
		{Resource: invoiceMarkers, Parent: invoices, Relations: []ResourceRelation{{"invoice_id", invoices}},
			typedFields: []typedField{markerDescription, {column: "color", detailPath: "cor", anchor: markerDescription.column}}},
	}
}

// storeMarkerRows copies a marker array that the markers column of a parent
// accepted into the typed rows. A parent that declares no marker collection
// keeps the payload only.
func (r Resource) storeMarkerRows(ctx context.Context, tx Tx, account string, id, parentRevision, revision int64, body json.RawMessage,
	source observationSource) error {
	collection, ok := r.spec().collectionNamed(markerRelation)
	if !ok {
		return nil
	}
	rows, observed, err := ownedRows(body, false)
	if err != nil || !observed {
		return err
	}
	return collection.Child.replaceChildLinks(ctx, tx, account, id, parentRevision, revision, rows, source, snapshotRow(collection.Child))
}
