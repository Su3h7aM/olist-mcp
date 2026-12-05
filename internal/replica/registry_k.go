package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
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
	quotes             = Resource{Name: "quotes", Label: "Quotes", Interval: 15 * time.Minute}
	quoteItems         = Resource{Name: "quote_items"}
	quoteTemplates     = Resource{Name: "quote_templates", Label: "Quote templates", Interval: 15 * time.Minute}
	quoteTemplateItems = Resource{Name: "quote_template_items"}
)

// A list item carries the summary of the proposal. Only the detail names the
// price list, the transaction type, the seller, the carrier and the money that
// the items add up to, so those fields are detail only.
var quoteTypedFields = []typedField{
	{column: "quote_number", detailPath: "numeroProposta"},
	// The response documents a free string, so the observation writes the slug of a
	// known word and keeps a word that the enum does not map (storeQuoteStatus).
	{column: "status", detailPath: "situacao", enum: quoteStatusScope, customEnum: true},
	{column: "date", cast: "date", detailPath: "data"},
	{column: "next_contact_at", cast: "date", detailPath: "dataProximoContato"},
	{column: "model_name", detailPath: "nomeModelo"},
	{column: "total_amount", cast: "numeric", detailPath: "valorTotal", money: true},
	{column: "subtotal_amount", cast: "numeric", detailPath: "valorSubtotal", detailOnly: true, money: true},
	{column: "note", detailPath: "observacao", detailOnly: true},
	{column: "introduction", detailPath: "introducao", detailOnly: true},
	{column: "signature", cast: "jsonb", detailPath: "assinatura", detailOnly: true},
	{column: "alternative_address", cast: "jsonb", detailPath: "enderecoAlternativo", detailOnly: true},
	{column: "commercial_conditions", cast: "jsonb", detailPath: "condicoesComerciais", detailOnly: true},
	{column: "general_conditions", cast: "jsonb", detailPath: "condicoesGerais", detailOnly: true},
	{column: "extras_description", detailPath: "extras,descricao", detailOnly: true},
	{column: "extras_total_amount", cast: "numeric", detailPath: "extras,total", detailOnly: true, money: true},
	{column: "discount_amount", cast: "numeric", detailPath: "extras,desconto", detailOnly: true, money: true},
	{column: "freight_amount", cast: "numeric", detailPath: "extras,frete", detailOnly: true, money: true},
	{column: "net_weight", cast: "numeric", detailPath: "extras,pesoLiq", detailOnly: true},
	{column: "gross_weight", cast: "numeric", detailPath: "extras,pesoBruto", detailOnly: true},
}

// An item has no Olist identity: the position in the proposal is its key.
var quoteItemTypedFields = []typedField{
	{column: "quantity", cast: "numeric", detailPath: "quantidade"},
	{column: "unit_price", cast: "numeric", detailPath: "valorUnitario", money: true},
	{column: "quote_additional_description", detailPath: "descrComplementarOrc"},
	{column: "availability_term", cast: "bigint", detailPath: "prazoDisponibilidade"},
}

var quoteRelations = []ResourceRelation{
	{"contact_id", Contacts}, {"price_list_id", priceLists}, {"transaction_type_id", transactionTypes},
	{"seller_id", sellers}, {"carrier_id", carriers}, {"shipping_method_id", shippingMethods},
	{"freight_method_id", freightMethods},
}

func parityGroupK() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: quotes, Reference: true, typedFields: quoteTypedFields, Relations: quoteRelations,
			Collections:   []Collection{{Child: quoteItems, Column: "items"}},
			ListOperation: ListQuotes, DecodePage: decodeQuotePage, StorePage: storeQuotePage,
			MarkerOperation: ListQuoteMarkers, StoreMarkers: storeQuoteMarkers, onReferenceDetail: storeQuoteDetail,
			Detail: DetailPolicy{Operation: GetQuote, PendingPredicate: detailPending, OrderBy: referenceOrder,
				MissingFields: ",detail_loaded=false", Store: quotes.StoreReferenceDetail,
				Refresh: standardDetailRefresh, Related: quoteRelatedReads, StoreRelated: storeQuoteRelated},
		},
		{
			Resource: quoteItems, Parent: quotes, typedFields: quoteItemTypedFields,
			Relations: []ResourceRelation{{"quote_id", quotes}, {"product_id", Products}},
		},
		{
			Resource: quoteTemplateItems, Parent: quoteTemplates, typedFields: quoteItemTypedFields,
			Relations: []ResourceRelation{{"quote_template_id", quoteTemplates}, {"product_id", Products}},
		},
		{
			// The template list is the complete record, so every field keeps its
			// value and the items stay in raw: no route reads them on their own.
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
			return storeQuoteObservation(ctx, tx, account, quotes, quoteItems, id, revision, body, false)
		})
}

// decodeQuotePage reads the proposal list. The shared decoder refuses a page
// object with more keys than the contract documents, and Olist adds keys (0096),
// so this one drops the extra keys before that check.
func decodeQuotePage(body []byte, limit, offset int64) (ListPage, error) {
	var page map[string]json.RawMessage
	if json.Unmarshal(body, &page) != nil || page == nil {
		return decodeReferencePage(body, limit, offset)
	}
	for key := range page {
		if key != "itens" && key != "paginacao" {
			delete(page, key)
		}
	}
	reduced, err := json.Marshal(page)
	if err != nil {
		return ListPage{}, telemetry.NewCause("invalid quote page")
	}
	return decodeReferencePage(reduced, limit, offset)
}

func storeQuoteTemplatePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return quoteTemplates.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID,
		func(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
			return storeQuoteObservation(ctx, tx, account, quoteTemplates, quoteTemplateItems, id, revision, body, false)
		})
}

// storeQuoteDetail writes what the reference store cannot: the keys that only
// the detail names, and the item collection that the detail replaces.
func storeQuoteDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return storeQuoteObservation(ctx, tx, account, quotes, quoteItems, id, revision, body, true)
}

// storeQuoteObservation applies one quote observation of a proposal or a
// template, together with the item collection that the page owns. A row that a
// newer observation replaced keeps what it wrote.
func storeQuoteObservation(ctx context.Context, tx Tx, account string, r, items Resource, id, revision int64, body []byte, detail bool) error {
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
	return r.storeCollection(ctx, tx, account, id, revision, revision, quote, "itens", items, detailSource(detail),
		items.storeQuoteItemRow)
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
	{"carrier_id", carriers.Name, "id", true},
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
			key, err := StoreReference(ctx, tx, account, ref.resource, revision, ref.value, false)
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

// storeQuoteStatus writes the reviewed slug of a known status word. The response
// documents a free string, so a word that the enum does not map stays as Olist
// writes it instead of failing the page.
func storeQuoteStatus(ctx context.Context, tx Tx, r Resource, id int64, quote fields) error {
	raw, present := quote["situacao"]
	if !present {
		return nil
	}
	status, err := quoteStatus(raw)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE `+r.Table()+` SET status=$2 WHERE id=$1`, id, status)
	return err
}

func quoteStatus(raw json.RawMessage) (*string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var word string
	if err := json.Unmarshal(raw, &word); err != nil {
		// A status code that the contract writes as a number.
		word = string(raw)
	}
	if word == "" {
		return nil, nil
	}
	slug, ok := vocabulary.English(vocabulary.Enum, quoteStatusScope, word)
	if !ok {
		return &word, nil
	}
	return &slug, nil
}

// storeQuoteItemRow writes one item of a proposal or of a template. The parent
// column comes from the child table's registered relation, and the writer
// reports whether it wrote the row of that position.
func (r Resource) storeQuoteItemRow(ctx context.Context, tx Tx, account string, parentID, ordinal, revision int64, body []byte) (bool, error) {
	spec, ok := ResourceByName(r.Name)
	if !ok {
		return false, telemetry.NewCause("unknown quote item resource")
	}
	column, ok := spec.ParentColumn()
	if !ok {
		return false, telemetry.NewCause("quote item has no parent relation")
	}
	item, err := decodeObject(body, telemetry.NewCause("invalid quote item"))
	if err != nil {
		return false, err
	}
	product, err := olistReference(item["produto"])
	if err != nil {
		return false, err
	}
	var productID *int64
	if product.ID() > 0 {
		productID, err = StoreReference(ctx, tx, account, Products.Name, revision, product, false)
		if err != nil {
			return false, err
		}
		if productID == nil {
			return false, telemetry.NewCause("unknown quote item product")
		}
	}
	typed := r.typedProjection(true, "i", "raw")
	tag, err := tx.Exec(ctx, `INSERT INTO `+r.Table()+` AS i
 (account_id,`+column+`,ordinal,raw,revision,synced_at,missed_scans,product_id`+typed.columns+`)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,$6`+typed.values+` FROM (SELECT $4::jsonb r) item
 ON CONFLICT (account_id,`+column+`,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 product_id=CASE WHEN $7 THEN excluded.product_id ELSE i.product_id END`+typed.assignments+`
 WHERE replica.observation_is_current(i.revision,excluded.revision,NULL,NULL)`,
		account, parentID, ordinal, json.RawMessage(body), revision, productID, product.Present())
	return tag.RowsAffected() == 1, err
}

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
