package replica

import (
	"bytes"
	"context"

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

// A list item carries the summary of the proposal. Only the detail names the
// price list, the transaction type, the seller, the carrier and the money that
// the items add up to, so those fields are detail only.
func quoteFields() []typedField {
	return columns(
		text("quote_number:numeroProposta"),
		// The response can contain status words outside the list filter enum.
		one(quoteStatusCodes.column("status", "situacao").written(customPresent)),
		dates("date:data next_contact_date:dataProximoContato"),
		text("model_name:nomeModelo"),
		numeric("total_amount:valorTotal"),
		detailOnly(
			numeric("subtotal_amount:valorSubtotal"),
			text("notes:observacao introduction:introducao"),
			objects("signature:assinatura alternative_address:enderecoAlternativo commercial_conditions:condicoesComerciais general_conditions:condicoesGerais"),
			text("extras_description:extras,descricao"),
			numeric("extras_total_amount:extras,total discount_amount:extras,desconto freight_amount:extras,frete net_weight:extras,pesoLiq gross_weight:extras,pesoBruto"),
		),
	)
}

// carrierRead reads one of the three links of the carrier, which is an object
// with an ID, or a bare identity. A null carrier clears the three of them, and a
// bare one names no method.
func carrierRead(method string) func(fields) (decoded.Reference, error) {
	return func(quote fields) (decoded.Reference, error) {
		raw := bytes.TrimSpace(quote["transportador"])
		whole, err := olistReference(raw)
		switch {
		case err != nil || len(raw) == 0:
			return decoded.Reference{}, err
		case string(raw) == "null":
			return whole, nil
		case raw[0] != '{':
			if method == "id" {
				return whole, nil
			}
			return decoded.Reference{}, nil
		case method == "id":
			return whole, nil
		}
		return olistReference(quote.nested("transportador")[method])
	}
}

// A field that an observation omits keeps its key, and a present value that names
// no row clears it. The list can carry any of them.
func quoteRelations() []ResourceRelation {
	named := func(column string, target Resource, key string) ResourceRelation {
		return ref(column, target, key).undocumented()
	}
	carrier := func(column string, target Resource, method string) ResourceRelation {
		return named(column, target, "transportador").readBy(carrierRead(method))
	}
	return []ResourceRelation{
		named("contact_id", Contacts, "contato"), named("price_list_id", priceLists, "listaPreco"),
		named("transaction_type_id", transactionTypes, "naturezaOperacao"), named("seller_id", sellers, "vendedor"),
		carrier("carrier_contact_id", Contacts, "id").asName(), carrier("shipping_method_id", shippingMethods, "idFormaEnvio"),
		carrier("freight_method_id", freightMethods, "idFormaFrete"),
	}
}

func quoteItemTable(r, parent Resource, column string) *Table {
	// An item has no Olist identity: the position in the proposal is its key.
	return &Table{Resource: r, Key: KeyPosition, Parent: parent, invalid: telemetry.NewCause("invalid quote item"),
		typedFields: columns(numeric("quantity:quantidade unit_price_amount:valorUnitario"),
			text("additional_description:descrComplementarOrc"), integers("availability_term:prazoDisponibilidade")),
		Relations: relations(rel(column, parent), catalogueRefs("produto"))}
}

func quoteItemCollection(child Resource) []Collection {
	return []Collection{{Child: child, Column: "items", path: "itens", strict: true}}
}

func quoteTables() []*Table {
	detail := referenceDetail(GetQuote)
	detail.Related, detail.StoreRelated = quoteRelatedReads, storeQuoteRelated
	// The template list is the complete record, so every field keeps its value and
	// the items stay in the list item: no route reads them on their own.
	templateFields := quoteFields()
	for i := range templateFields {
		templateFields[i].detailOnly = false
	}
	templateItems := quoteItemCollection(quoteTemplateItems)
	templateItems[0].onList = true
	return []*Table{
		{Resource: quotes, Reference: true, typedFields: quoteFields(), Relations: quoteRelations(),
			Collections:   quoteItemCollection(quoteItems),
			ListOperation: ListQuotes, MarkerOperation: ListQuoteMarkers, StoreMarkers: storeQuoteMarkers, onRecord: true, Detail: detail},
		quoteItemTable(quoteItems, quotes, "quote_id"),
		quoteItemTable(quoteTemplateItems, quoteTemplates, "quote_template_id"),
		{Resource: quoteTemplates, Reference: true, typedFields: templateFields, Relations: quoteRelations(),
			Collections: templateItems, ListOperation: ListQuoteModels, Unpaginated: true},
	}
}

// storeQuoteMarkers keeps the marker list of one proposal. The contract
// documents a description and a colour, and a marker can carry more (0096), so
// only the description is required and the column keeps the whole item.
func storeQuoteMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	if id <= 0 || !validMarkers(body) {
		return telemetry.NewCause("invalid quote markers")
	}
	return quotes.storeMarkerArray(ctx, tx, account, id, revision, body, markersAfterList, authoritativeObservation)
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
