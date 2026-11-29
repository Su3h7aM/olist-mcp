package replica

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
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
	key    string
	scalar bool
}

var invoiceReferences = []invoiceReference{
	{ResourceRelation{"contact_id", Contacts}, "cliente", false},
	{ResourceRelation{"seller_id", sellers}, "vendedor", false},
	{ResourceRelation{"shipping_method_id", shippingMethods}, "idFormaEnvio", true},
	{ResourceRelation{"freight_method_id", freightMethods}, "idFormaFrete", true},
	{ResourceRelation{"intermediary_id", intermediaries}, "idIntermediador", true},
	{ResourceRelation{"transaction_type_id", transactionTypes}, "idNaturezaOperacao", true},
	{ResourceRelation{"payment_type_id", paymentTypes}, "idFormaPagamento", true},
	{ResourceRelation{"payment_method_id", paymentMethods}, "idMeioPagamento", true},
	{ResourceRelation{"ecommerce_channel_id", ecommerce}, "ecommerce", false},
}

func groupFResources() []ResourceSpec {
	relations := make([]ResourceRelation, 0, len(invoiceReferences))
	for _, ref := range invoiceReferences {
		relations = append(relations, ref.ResourceRelation)
	}
	specs := []ResourceSpec{
		{Resource: invoices, Reference: true, Relations: relations, typedFields: invoiceFields,
			ListOperation: "ListarNotasFiscaisAction", DecodePage: decodeReferencePage, StorePage: storeInvoicePage,
			MarkerOperation: getInvoiceMarkers, StoreMarkers: storeInvoiceMarkers, onReferenceDetail: storeInvoiceDetailFields,
			Detail: DetailPolicy{Operation: "ObterNotaFiscalAction", PendingPredicate: detailPending,
				OrderBy: referenceOrder, MissingFields: ",detail_loaded=false", Store: invoices.StoreReferenceDetail,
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

// The dictionary supplies the SQL projection so list and detail use the same slugs.
func invoiceEnum(scope string) func(string) string {
	scope = schemaProperties + scope
	codes := make(map[string]string)
	for _, item := range vocabulary.Inventory() {
		if item.Kind == vocabulary.Enum && item.Scope == scope {
			slug, ok := vocabulary.English(item.Kind, scope, item.Olist)
			if !ok {
				panic("unmapped invoice enum: " + item.Key.String())
			}
			codes[item.Olist] = slug
		}
	}
	if len(codes) == 0 {
		panic("unknown invoice enum: " + scope)
	}
	body, _ := json.Marshal(codes)
	lookup := "'" + strings.ReplaceAll(string(body), "'", "''") + "'::jsonb"
	return func(value string) string {
		// The column rejects the empty slug for unknown codes.
		return "CASE WHEN " + value + " IS NOT NULL THEN COALESCE(" + lookup + "->>(" + value + "),'') END"
	}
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

func storeInvoiceMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var markers []fields
	if id <= 0 || json.Unmarshal(body, &markers) != nil || markers == nil {
		return fmt.Errorf("invalid invoice markers")
	}
	for _, marker := range markers {
		var description, color string
		if marker == nil || marker["descricao"] != nil && json.Unmarshal(marker["descricao"], &description) != nil ||
			marker["cor"] != nil && json.Unmarshal(marker["cor"], &color) != nil {
			return fmt.Errorf("invalid invoice marker")
		}
	}
	return invoices.storeMarkerArray(ctx, tx, account, id, revision, body, "")
}

func invoiceRelatedReads(id int64, body []byte) ([]RelatedRead, error) {
	_, items, err := invoiceObservation(body)
	if err != nil {
		return nil, err
	}
	reads := []RelatedRead{{Operation: getInvoiceMarkers, PathIDs: map[string]int64{"idNota": id}}}
	for _, item := range items {
		if item.id > 0 {
			reads = append(reads, RelatedRead{Operation: getInvoiceItem, PathIDs: map[string]int64{"idNota": id, "idItem": item.id}})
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
		return fmt.Errorf("unknown invoice related operation %s", read.Operation)
	}
}

func currentInvoice(ctx context.Context, tx Tx, account string, id, revision int64) (int64, error) {
	var parent int64
	err := tx.QueryRow(ctx, `SELECT COALESCE((SELECT id FROM replica.invoices
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND deleted_at IS NULL),0)`, account, id, revision).Scan(&parent)
	return parent, err
}

func invoiceReferenceBody(raw json.RawMessage, scalar bool) json.RawMessage {
	if !scalar || string(raw) == "null" {
		return raw
	}
	var id int64
	if json.Unmarshal(raw, &id) != nil {
		var text string
		if json.Unmarshal(raw, &text) == nil {
			id, _ = strconv.ParseInt(text, 10, 64)
		}
	}
	if id <= 0 {
		return nil
	}
	return json.RawMessage(fmt.Sprintf(`{"id":%d}`, id))
}

// Olist date-time strings can carry their own offset. A local timestamp uses
// the same business time zone as the other Olist observations.
func invoiceTimestamp(value string) string {
	value = "NULLIF(" + value + ",'')"
	return "CASE WHEN " + value + " ~ '(Z|[+-][0-9]{2}:?[0-9]{2})$' THEN " + value + "::timestamptz ELSE " + value + "::timestamp AT TIME ZONE 'America/Sao_Paulo' END"
}
