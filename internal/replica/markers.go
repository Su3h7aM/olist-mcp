package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

var (
	orderMarkers   = Resource{Name: "order_markers"}
	invoiceMarkers = Resource{Name: "invoice_markers"}
)

const (
	markerRelation = "markers"
	// A route marker observation is older than a list that came after it.
	markersAfterList = " AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)"
)

// markerTables declares the marker collection of each parent that has one. A
// marker's position is its key. Only some responses document a color.
func markerTables(parents []*Table) []*Table {
	description := typedField{column: "description", detailPath: "descricao"}
	color := typedField{column: "color", detailPath: "cor"}
	invoiceColor := color
	// The invoice route omits the color that its detail provides for the same label.
	invoiceColor.anchor = description.column
	var tables []*Table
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
		for _, parent := range parents {
			if parent.Resource == marker.parent {
				parent.Collections = append(parent.Collections, Collection{Child: marker.child, Column: markerRelation})
			}
		}
		tables = append(tables, &Table{Resource: marker.child, Key: KeyPosition, rows: snapshotRows, Parent: marker.parent,
			Relations: []ResourceRelation{rel(marker.key, marker.parent)}, typedFields: marker.fields})
	}
	return tables
}

// validMarkers reports whether body is a marker array whose items carry the
// documented description. A key that the contract does not list stays in the JSON
// (0109 rule 1). A null body is no observation: it must not replace the markers
// that the replica holds.
func validMarkers(body []byte) bool {
	var markers []fields
	if json.Unmarshal(body, &markers) != nil || markers == nil {
		return false
	}
	return !slices.ContainsFunc(markers, func(f fields) bool { return f == nil || f["descricao"] == nil })
}

// noObservation reports a marker body that keeps the stored markers.
func noObservation(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) == 0 || string(trimmed) == "null"
}

// markerRoute returns the store of a marker route that checks its list with valid.
func (r Resource) markerRoute(guard string) BodyStore {
	return func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
		return r.storeMarkers(ctx, tx, account, id, revision, body, guard)
	}
}

// storeMarkers stores the marker list of one record. A null or empty body is no
// observation, so the stored markers stay.
func (r Resource) storeMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, guard string) error {
	if noObservation(body) {
		return nil
	}
	if id <= 0 || !validMarkers(body) {
		return telemetry.NewCause("invalid resource markers")
	}
	return r.storeMarkerArray(ctx, tx, account, id, revision, body, guard, authoritativeObservation)
}

// storeMarkerArray fences the marker observation before replacing its rows.
func (r Resource) storeMarkerArray(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, guard string,
	source observationSource) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	var parentRevision int64
	err := tx.QueryRow(ctx, `INSERT INTO `+r.Table()+` AS p (account_id,olist_id,revision,markers_present,markers_revision)
 VALUES ($1,$2,$3,true,$3)
 ON CONFLICT (account_id,olist_id) DO UPDATE SET markers_present=true, markers_revision=excluded.markers_revision
 WHERE p.deleted_at IS NULL`+guard+`
 AND replica.observation_is_current(COALESCE(p.markers_revision,0), excluded.markers_revision, NULL, NULL)
 RETURNING p.revision`, account, id, revision).Scan(&parentRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return r.storeMarkerRows(ctx, tx, account, id, parentRevision, revision, body, source)
}

func (r Resource) storeMarkerRows(ctx context.Context, tx Tx, account string, id, parentRevision, revision int64, body json.RawMessage,
	source observationSource) error {
	rows, observed, err := ownedRows(body, false)
	if err != nil || !observed {
		return err
	}
	for _, collection := range r.table().Collections {
		if collection.Column == markerRelation {
			return collection.Child.replaceOrdinalRows(ctx, tx, account, id, parentRevision, revision, rows, source, collection.Child.table().writeRow)
		}
	}
	return telemetry.NewCause("undeclared marker collection")
}
