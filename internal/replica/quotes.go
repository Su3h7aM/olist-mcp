package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Parity group K holds the quotes of docs/replica-parity.md section 4: the
// proposal list, its detail with the item collection, the markers that a route
// of their own returns, and the templates that an account keeps for new
// proposals.
const (
	ListQuotes       = "ListarOrcamentosAction"
	GetQuote         = "ObterOrcamentoAction"
	ListQuoteMarkers = "ListarMarcadoresOrcamentoAction"
	ListQuoteModels  = "ListarModelosOrcamentoAction"

	// The contract documents the proposal status as the enum of the list filter,
	// not as a field of the response, so the filter scope names the states.
	quoteStatusScope = "query/" + ListQuotes + "/situacao"
)

var (
	quotes             = Resource{Name: "quotes", Label: "Quotes", Cadence: cadenceDocuments}
	quoteItems         = Resource{Name: "quote_items"}
	quoteTemplates     = Resource{Name: "quote_templates", Label: "Quote templates", Cadence: cadenceReference}
	quoteTemplateItems = Resource{Name: "quote_template_items"}
)

var quoteStatusField = quoteStatusCodes.field(typedField{column: "status", detailPath: "situacao", customEnum: true})

// A list item carries the summary of the proposal. Only the detail names the
// price list, the transaction type, the seller, the carrier and the money that
// the items add up to, so those fields are detail only.
var quoteTypedFields = []typedField{
	{column: "quote_number", detailPath: "numeroProposta"},
	quoteStatusField,
	{column: "date", cast: "date", detailPath: "data"},
	{column: "next_contact_date", cast: "date", detailPath: "dataProximoContato"},
	{column: "model_name", detailPath: "nomeModelo"},
	{column: "total_amount", cast: "numeric", detailPath: "valorTotal"},
	{column: "subtotal_amount", cast: "numeric", detailPath: "valorSubtotal", detailOnly: true},
	{column: "notes", detailPath: "observacao", detailOnly: true},
	{column: "introduction", detailPath: "introducao", detailOnly: true},
	{column: "signature", cast: "jsonb", detailPath: "assinatura", detailOnly: true},
	{column: "alternative_address", cast: "jsonb", detailPath: "enderecoAlternativo", detailOnly: true},
	{column: "commercial_conditions", cast: "jsonb", detailPath: "condicoesComerciais", detailOnly: true},
	{column: "general_conditions", cast: "jsonb", detailPath: "condicoesGerais", detailOnly: true},
	{column: "extras_description", detailPath: "extras,descricao", detailOnly: true},
	{column: "extras_total_amount", cast: "numeric", detailPath: "extras,total", detailOnly: true},
	{column: "discount_amount", cast: "numeric", detailPath: "extras,desconto", detailOnly: true},
	{column: "freight_amount", cast: "numeric", detailPath: "extras,frete", detailOnly: true},
	{column: "net_weight", cast: "numeric", detailPath: "extras,pesoLiq", detailOnly: true},
	{column: "gross_weight", cast: "numeric", detailPath: "extras,pesoBruto", detailOnly: true},
}

// An item has no Olist identity: the position in the proposal is its key.
var quoteItemTypedFields = []typedField{
	{column: "quantity", cast: "numeric", detailPath: "quantidade"},
	{column: "unit_price_amount", cast: "numeric", detailPath: "valorUnitario"},
	{column: "additional_description", detailPath: "descrComplementarOrc"},
	{column: "availability_term", cast: "bigint", detailPath: "prazoDisponibilidade"},
}

var quoteRelations = []ResourceRelation{
	{"contact_id", Contacts}, {"price_list_id", priceLists}, {"transaction_type_id", transactionTypes},
	{"seller_id", sellers}, {"carrier_contact_id", Contacts}, {"shipping_method_id", shippingMethods},
	{"freight_method_id", freightMethods},
}

func quoteSpecs() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: quotes, Reference: true, typedFields: quoteTypedFields, Relations: quoteRelations,
			Collections:   []Collection{{Child: quoteItems, Column: "items"}},
			ListOperation: ListQuotes, DecodePage: decodeReferencePage, StorePage: storeQuotePage,
			MarkerOperation: ListQuoteMarkers, StoreMarkers: storeQuoteMarkers, onReferenceDetail: storeQuoteDetail,
			Detail: DetailPolicy{Operation: GetQuote, PendingPredicate: detailPending,
				MissingFields: ",detail_loaded=false", Store: quotes.StoreReferenceDetail,
				Related: quoteRelatedReads, StoreRelated: storeQuoteRelated},
		},
		{
			Resource: quoteItems, Parent: quotes, typedFields: quoteItemTypedFields,
			Relations: []ResourceRelation{{"quote_id", quotes}, {"product_id", Products}, {"service_id", Services}},
		},
		{
			Resource: quoteTemplateItems, Parent: quoteTemplates, typedFields: quoteItemTypedFields,
			Relations: []ResourceRelation{{"quote_template_id", quoteTemplates}, {"product_id", Products}, {"service_id", Services}},
		},
		{
			// The template list is the complete record, so every field keeps its
			// value and the items stay in the list item: no route reads them on their own.
			Resource: quoteTemplates, Reference: true, typedFields: quoteTemplateFields(), Relations: quoteRelations,
			Collections:   []Collection{{Child: quoteTemplateItems, Column: "items"}},
			ListOperation: ListQuoteModels, Unpaginated: true,
			DecodePage: quoteTemplates.decodeReferenceArray, StorePage: storeQuoteTemplatePage,
		},
	}
}

func quoteTemplateFields() []typedField {
	fields := slices.Clone(quoteTypedFields)
	for i := range fields {
		fields[i].detailOnly = false
	}
	return fields
}

func storeQuotePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return quotes.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID,
		func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
			return storeQuoteObservation(ctx, tx, account, quotes, quoteItems, quoteItemRow, id, revision, body, false)
		})
}

func storeQuoteTemplatePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return quoteTemplates.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID,
		func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
			return storeQuoteObservation(ctx, tx, account, quoteTemplates, quoteTemplateItems, quoteTemplateItemRow, id, revision, body, false)
		})
}

// storeQuoteDetail writes what the reference store cannot: the keys that only
// the detail names, and the item collection that the detail replaces.
func storeQuoteDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return storeQuoteObservation(ctx, tx, account, quotes, quoteItems, quoteItemRow, id, revision, body, true)
}

// storeQuoteObservation applies one quote observation of a proposal or a
// template, together with the item collection that the page owns. A row that a
// newer observation replaced keeps what it wrote.
func storeQuoteObservation(ctx context.Context, tx Tx, account string, r, items Resource, row childLinkWriter, id, revision int64, body []byte, detail bool) error {
	localID, err := currentRow(ctx, tx, r, account, id, revision)
	if err != nil || localID == 0 {
		return err
	}
	var quote fields
	if json.Unmarshal(body, &quote) != nil || quote == nil {
		return telemetry.NewCause("invalid quote")
	}
	if err := storeQuoteLinks(ctx, tx, account, r, localID, revision, quote); err != nil {
		return err
	}
	if err := storeQuoteStatus(ctx, tx, r, localID, quote); err != nil {
		return err
	}
	// A proposal names its items only in the detail; a template names them in its
	// list, and no detail stage fetches them again.
	if detail != r.HasDetailStage() {
		return nil
	}
	return r.storeCollection(ctx, tx, account, id, revision, revision, quote, "itens", items, detailSource(detail), row)
}

// A quote reference is an object with an ID, or, inside the carrier, a bare ID.
type quoteReferenceSpec struct {
	column, resource, field string
	carrier                 bool
}

var quoteReferenceSpecs = []quoteReferenceSpec{
	{"contact_id", Contacts.Name, "contato", false},
	{"price_list_id", priceLists.Name, "listaPreco", false},
	{"transaction_type_id", transactionTypes.Name, "naturezaOperacao", false},
	{"seller_id", sellers.Name, "vendedor", false},
	{"carrier_contact_id", Contacts.Name, "id", true},
	{"shipping_method_id", shippingMethods.Name, "idFormaEnvio", true},
	{"freight_method_id", freightMethods.Name, "idFormaFrete", true},
}

// quoteReferences lists the rows that a proposal or a template names. A field
// that the observation omits keeps its key, a present value that names no row
// clears it, and an invalid value fails the observation.
func quoteReferences(quote fields) ([]reference, error) {
	value := quote["transportador"]
	trimmed := bytes.TrimSpace(value)
	null := len(trimmed) != 0 && string(trimmed) == "null"
	object := len(trimmed) != 0 && !null && trimmed[0] == '{'
	whole, err := olistReference(value)
	if err != nil {
		return nil, err
	}
	var methods fields
	if object {
		methods = quote.nested("transportador")
	}
	references := make([]reference, 0, len(quoteReferenceSpecs))
	for _, spec := range quoteReferenceSpecs {
		var ref decoded.Reference
		switch {
		case !spec.carrier:
			if ref, err = olistReference(quote[spec.field]); err != nil {
				return nil, err
			}
		case null:
			// A null carrier clears its three links.
			ref = whole
		case object && spec.field == "id":
			ref = whole
		case object:
			if ref, err = olistReference(methods[spec.field]); err != nil {
				return nil, err
			}
		case spec.field == "id":
			// A scalar carrier is the identity itself.
			ref = whole
		}
		references = append(references, reference{column: spec.column, resource: spec.resource, value: ref})
	}
	return references, nil
}

// storeQuoteLinks keeps the rows that the observation names and points the
// columns at them. A field that the observation omits keeps its key, and a
// present field that names no row clears it.
func storeQuoteLinks(ctx context.Context, tx Tx, account string, r Resource, id, revision int64, quote fields) error {
	references, err := quoteReferences(quote)
	if err != nil {
		return err
	}
	keys := make(map[string]*int64, len(references))
	for _, ref := range references {
		if !ref.value.Present() {
			continue
		}
		if ref.value.ID() > 0 {
			key, err := ref.store(ctx, tx, account, revision)
			if err != nil {
				return err
			}
			keys[ref.column] = key
			continue
		}
		keys[ref.column] = nil
	}
	args := []any{id}
	var assignments []string
	for _, ref := range references {
		if !ref.value.Present() {
			continue
		}
		args = append(args, keys[ref.column])
		assignments = append(assignments, fmt.Sprintf("%s=$%d", ref.column, len(args)))
	}
	if len(assignments) == 0 {
		return nil
	}
	_, err = tx.Exec(ctx, `UPDATE `+r.Table()+` SET `+strings.Join(assignments, ",")+` WHERE id=$1`, args...)
	return err
}

// The quote response can contain status words outside the list filter enum.
func storeQuoteStatus(ctx context.Context, tx Tx, r Resource, id int64, quote fields) error {
	_, present := quote[quoteStatusField.detailPath]
	if !present {
		return nil
	}
	status, err := quoteStatusField.codeValue(quote)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE `+r.Table()+` SET status=$2 WHERE id=$1`, id, status)
	return err
}

var (
	quoteItemRow         = quoteItems.ordinalRow(telemetry.NewCause("invalid quote item"), observedRow, catalogueRow("produto"))
	quoteTemplateItemRow = quoteTemplateItems.ordinalRow(telemetry.NewCause("invalid quote item"), observedRow, catalogueRow("produto"))
)

// storeQuoteMarkers keeps the marker list of one proposal. The contract
// documents a description and a colour, and a marker can carry more (0096), so
// only the description is required and the column keeps the whole item.
func storeQuoteMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	var markers []fields
	if id <= 0 || json.Unmarshal(body, &markers) != nil || markers == nil ||
		slices.ContainsFunc(markers, func(marker fields) bool { return marker == nil || marker["descricao"] == nil }) {
		return telemetry.NewCause("invalid quote markers")
	}
	return quotes.storeMarkerArray(ctx, tx, account, id, revision, body,
		" AND (p.list_revision IS NULL OR p.list_revision < excluded.markers_revision)", authoritativeObservation)
}

// quoteRelatedReads reads the marker route, because no proposal response
// carries the markers.
func quoteRelatedReads(id int64, _ []byte) ([]RelatedRead, error) {
	return []RelatedRead{{Resource: quotes.Name, Operation: ListQuoteMarkers, PathIDs: map[string]int64{"idOrcamento": id}}}, nil
}

func storeQuoteRelated(ctx context.Context, tx Tx, account string, id, _ int64, read RelatedRead, revision int64, body []byte) error {
	if read.Operation != ListQuoteMarkers {
		return telemetry.NewCause("unknown quote related operation")
	}
	return storeQuoteMarkers(ctx, tx, account, id, revision, body)
}
