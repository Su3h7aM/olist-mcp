package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	getInvoiceItem    = "ObterItemNotaFiscalAction"
	getInvoiceMarkers = "ObterMarcadoresNotaFiscalAction"
)

var (
	invoices     = Resource{Name: "invoices", Label: "Invoices", Interval: 15 * time.Minute}
	invoiceItems = Resource{Name: "invoice_items"}
)

type invoiceReference struct {
	ResourceRelation
	key  string
	list bool
}

var invoiceReferences = []invoiceReference{
	{ResourceRelation{"contact_id", Contacts}, "cliente", true},
	{ResourceRelation{"seller_id", sellers}, "vendedor", true},
	{ResourceRelation{"shipping_method_id", shippingMethods}, "idFormaEnvio", true},
	{ResourceRelation{"freight_method_id", freightMethods}, "idFormaFrete", true},
	{ResourceRelation{"intermediary_id", intermediaries}, "idIntermediador", false},
	{ResourceRelation{"transaction_type_id", transactionTypes}, "idNaturezaOperacao", false},
	{ResourceRelation{"payment_type_id", paymentTypes}, "idFormaPagamento", false},
	{ResourceRelation{"payment_method_id", paymentMethods}, "idMeioPagamento", false},
	{ResourceRelation{"ecommerce_channel_id", ecommerce}, "ecommerce", true},
}

func groupFResources() []ResourceSpec {
	relations := make([]ResourceRelation, 0, len(invoiceReferences))
	listPaths := make(map[string]string, len(invoiceReferences))
	for _, ref := range invoiceReferences {
		relations = append(relations, ref.ResourceRelation)
		if ref.list {
			listPaths[ref.Column] = ref.key
		}
	}
	for _, origin := range invoiceOrigins {
		relations = append(relations, origin.ResourceRelation)
	}
	specs := []ResourceSpec{
		{Resource: invoices, Reference: true, Relations: relations, listReferencePaths: listPaths, typedFields: invoiceFields,
			Collections:   []Collection{markerCollection(invoiceMarkers), integratedPaymentCollection(invoiceIntegratedPayments)},
			ListOperation: "ListarNotasFiscaisAction", DecodePage: decodeReferencePage, StorePage: storeInvoicePage,
			MarkerOperation: getInvoiceMarkers, StoreMarkers: storeInvoiceMarkers, onReferenceDetail: storeInvoiceDetailFields,
			Detail: DetailPolicy{Operation: "ObterNotaFiscalAction", PendingPredicate: detailPending,
				PendingDate: issueDate, OrderBy: referenceOrder, MissingFields: ",detail_loaded=false", Store: invoices.StoreReferenceDetail,
				Refresh: standardDetailRefresh, Related: invoiceRelatedReads, StoreRelated: storeInvoiceRelated}},
		{Resource: invoiceItems, Parent: invoices, typedFields: invoiceItemFields,
			Relations: []ResourceRelation{{"invoice_id", invoices}, {"product_id", Products}},
			Detail:    DetailPolicy{Operation: getInvoiceItem}},
	}
	for _, child := range invoiceCollections {
		spec := child.ResourceSpec
		for _, ref := range child.references {
			spec.Relations = append(spec.Relations, ref.ResourceRelation)
		}
		specs = append(specs, spec)
	}
	return specs
}

func storeInvoicePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return invoices.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID,
		func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
			return storeInvoiceObservation(ctx, tx, account, id, revision, body, false)
		})
}

func storeInvoiceDetailFields(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return storeInvoiceObservation(ctx, tx, account, id, revision, body, true)
}

// storeInvoiceMarkers stores the answer of the marker route.
func storeInvoiceMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return storeInvoiceMarkerArray(ctx, tx, account, id, revision, body, authoritativeObservation)
}

func storeInvoiceMarkerArray(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, source observationSource) error {
	// A null or empty body is no observation, so the stored markers stay.
	if trimmed := bytes.TrimSpace(body); len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	var markers []fields
	if id <= 0 || json.Unmarshal(body, &markers) != nil || markers == nil {
		return telemetry.NewCause("invalid invoice markers")
	}
	for _, marker := range markers {
		var description, color string
		if marker == nil || marker["descricao"] != nil && json.Unmarshal(marker["descricao"], &description) != nil ||
			marker["cor"] != nil && json.Unmarshal(marker["cor"], &color) != nil {
			return telemetry.NewCause("invalid invoice marker")
		}
	}
	return invoices.storeMarkerArray(ctx, tx, account, id, revision, body, "", source)
}

func invoiceRelatedReads(id int64, body []byte) ([]RelatedRead, error) {
	_, items, err := invoiceObservation(body)
	if err != nil {
		return nil, err
	}
	reads := []RelatedRead{{Resource: invoices.Name, Operation: getInvoiceMarkers, PathIDs: map[string]int64{"idNota": id}}}
	for _, item := range items {
		if item.id > 0 {
			reads = append(reads, RelatedRead{Resource: invoiceItems.Name, Operation: getInvoiceItem, PathIDs: map[string]int64{"idNota": id, "idItem": item.id}})
		}
	}
	return reads, nil
}

func storeInvoiceRelated(ctx context.Context, tx Tx, account string, id, parentRevision int64, read RelatedRead, revision int64, body []byte) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	parent, err := currentInvoice(ctx, tx, account, id, parentRevision)
	if err != nil || parent == 0 {
		return err
	}
	switch read.Operation {
	case getInvoiceMarkers:
		return storeInvoiceMarkers(ctx, tx, account, id, revision, body)
	case getInvoiceItem:
		return storeInvoiceItemDetail(ctx, tx, account, parent, read.PathIDs["idItem"], revision, body)
	default:
		return telemetry.NewCause("unknown invoice related operation")
	}
}

func currentInvoice(ctx context.Context, tx Tx, account string, id, revision int64) (int64, error) {
	return currentRow(ctx, tx, invoices, account, id, revision)
}

// Olist date-time strings can carry their own offset. A local timestamp uses
// the same business time zone as the other Olist observations.
func invoiceTimestamp(value string) string {
	value = olistTemporal(value)
	return "CASE WHEN " + value + " ~ '(Z|[+-][0-9]{2}:?[0-9]{2})$' THEN " + value + "::timestamptz ELSE " + value + "::timestamp AT TIME ZONE 'America/Sao_Paulo' END"
}
