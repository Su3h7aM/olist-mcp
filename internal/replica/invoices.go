package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type invoiceItem struct {
	id      int64
	body    json.RawMessage
	product json.RawMessage
}

// invoiceItemRows validates the items of an invoice response. A nil result means
// that the response carries no item collection.
func invoiceItemRows(invoice fields) ([]invoiceItem, error) {
	bodies, err := invoice.collection("itens")
	if err != nil {
		return nil, err
	}
	var items []invoiceItem
	if bodies.Present() {
		items = make([]invoiceItem, 0, len(bodies.Rows()))
	}
	seen := make(map[int64]bool)
	for _, body := range bodies.Rows() {
		var item fields
		var id int64
		if json.Unmarshal(body, &item) != nil || item == nil {
			return nil, telemetry.NewCause("invalid invoice item")
		}
		if raw := item["idItem"]; raw != nil && (json.Unmarshal(raw, &id) != nil || id < 0) {
			return nil, telemetry.NewCause("invalid invoice item ID")
		}
		if id > 0 && seen[id] {
			return nil, telemetry.NewCause("repeated invoice item ID")
		}
		seen[id] = id > 0
		items = append(items, invoiceItem{id, body, item["idProduto"]})
	}
	return items, nil
}

// storeInvoice stores what an invoice list item or detail carries beyond its
// columns: the origin, the markers and the items.
func storeInvoice(ctx context.Context, tx Tx, r record) error {
	items, err := invoiceItemRows(r.item)
	if err != nil {
		return err
	}
	if err := storeInvoiceOrigin(ctx, tx, r); err != nil {
		return err
	}
	if raw := r.item["marcadores"]; raw != nil && string(raw) != "null" {
		// The contract documents markers in the detail only.
		if err := storeInvoiceMarkerArray(ctx, tx, r.account, r.id, r.revision, raw, detailSource(r.detail)); err != nil {
			return err
		}
	}
	if items == nil {
		return nil
	}
	return storeInvoiceItems(ctx, tx, r, items)
}

// An item with an Olist identity keeps it; any other item has its position. A
// list cannot replace the record that the item route returned.
func invoiceItemSQL(conflict string) string {
	typed := projectFields(invoiceItems.table().typedFields, false, "p", "raw")
	return `INSERT INTO replica.invoice_items AS p
 (account_id,invoice_id,olist_id,ordinal,raw,revision,product_id,service_id` + typed.columns + `)
 SELECT $1,$2,$3,$4,r,$6,$7,$8` + typed.values + ` FROM (SELECT $5::jsonb r) item
 ON CONFLICT ` + conflict + ` DO UPDATE SET
 ordinal=excluded.ordinal,
 raw=CASE WHEN p.detail_loaded AND p.deleted_at IS NULL THEN p.raw ELSE excluded.raw END,
 detail_loaded=p.detail_loaded AND p.deleted_at IS NULL,
 revision=excluded.revision,synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,` +
		catalogueAssignment("p", "raw", "idProduto") + typed.assignments + `
 WHERE p.invoice_id=excluded.invoice_id AND replica.observation_is_current(p.revision,excluded.revision,NULL,NULL)`
}

func storeInvoiceItems(ctx context.Context, tx Tx, r record, items []invoiceItem) error {
	for ordinal, item := range items {
		productRef, err := olistReference(item.product)
		if err != nil {
			return err
		}
		link, err := storeCatalogueReference(ctx, tx, r.account, r.revision, productRef, "")
		if err != nil {
			return err
		}
		var id *int64
		conflict := "(invoice_id,ordinal) WHERE olist_id IS NULL"
		if item.id > 0 {
			id = &item.id
			conflict = "(account_id,olist_id)"
		}
		statement := invoiceItems.table().compiled(conflict, func() string { return invoiceItemSQL(conflict) })
		if _, err = tx.Exec(ctx, statement, r.account, r.row, id, ordinal, item.body, r.revision, link.product, link.service); err != nil {
			return err
		}
	}
	if !r.detail {
		return nil
	}
	// The upserts gave every row of the detail its revision.
	return retireChildren(ctx, tx, invoiceItems, "invoice_id", "id", r.account, r.row, r.revision, []int64{}, authoritativeObservation, nil)
}

func storeInvoiceItemDetail(ctx context.Context, tx Tx, account string, parent, id, revision int64, body []byte) error {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") != id {
		return telemetry.NewCause("invalid invoice item detail")
	}
	productRef, err := olistReference(item["idProduto"])
	if err != nil {
		return err
	}
	link, err := storeCatalogueReference(ctx, tx, account, revision, productRef, itemType(body))
	if err != nil {
		return err
	}
	typed := projectFields(invoiceItems.table().typedFields, true, "p", "raw")
	_, err = tx.Exec(ctx, `UPDATE replica.invoice_items p SET raw=r,revision=$4,
 detail_loaded=true,synced_at=statement_timestamp(),product_id=CASE WHEN r ? 'idProduto' THEN $6 ELSE p.product_id END,
 service_id=CASE WHEN r ? 'idProduto' THEN $7 ELSE p.service_id END`+typed.observedAssignments+`
 FROM (SELECT $3::jsonb r) item WHERE p.account_id=$1 AND p.olist_id=$2 AND p.invoice_id=$5
 AND p.deleted_at IS NULL AND replica.observation_is_current(p.revision,$4,NULL,NULL)`, account, id, body, revision, parent, link.product, link.service)
	return err
}

const invoiceOriginScope = schemaProperties + "NotaFiscalOrigemModelResponse/properties/tipo"

// The origin of an invoice names one of four documents.
var invoiceOrigins = []struct {
	ResourceRelation
	kind string
}{
	{rel("origin_order_id", Orders), "venda"},
	{rel("origin_purchase_order_id", PurchaseOrders), "pedido_compra"},
	{rel("origin_invoice_id", invoices), "notafiscal"},
	{rel("origin_service_order_id", ServiceOrders), "ordemservico"},
}

// invoiceOriginValues reads the two fields of an origin. A null origin, or a null
// or absent field, is no value.
func invoiceOriginValues(raw json.RawMessage) (kind, id *string, err error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil, nil
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, nil, telemetry.NewCause("invalid invoice origin")
	}
	read := func(key string) (*string, error) {
		value, present := object[key]
		if !present || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, nil
		}
		var text string
		if json.Unmarshal(value, &text) != nil {
			var number json.Number
			if json.Unmarshal(value, &number) != nil {
				return nil, telemetry.NewCause("invalid invoice origin field")
			}
			text = number.String()
		}
		return &text, nil
	}
	if kind, err = read("tipo"); err != nil {
		return nil, nil, err
	}
	id, err = read("id")
	return kind, id, err
}

// storeInvoiceOrigin replaces the complete origin when a response carries it.
func storeInvoiceOrigin(ctx context.Context, tx Tx, r record) error {
	raw := r.item["origem"]
	if raw == nil {
		return nil
	}
	kind, id, err := invoiceOriginValues(raw)
	if err != nil {
		return err
	}
	var targets [4]*int64
	if kind != nil && *kind == "" {
		kind = nil
	}
	if kind != nil && id != nil {
		parsed, parseErr := strconv.ParseInt(strings.TrimSpace(*id), 10, 64)
		if parseErr == nil && parsed > 0 {
			for i, origin := range invoiceOrigins {
				if *kind != origin.kind || origin.Target == invoices && parsed == r.id {
					continue
				}
				value, err := decoded.ReferenceOf([]byte(strconv.FormatInt(parsed, 10)))
				if err != nil {
					return err
				}
				targets[i], err = storeDocumentReference(ctx, tx, r.account, origin.Target, r.revision, value)
				if err != nil {
					return err
				}
			}
		}
	}
	_, err = tx.Exec(ctx, `UPDATE replica.invoices SET origin_type=$3,origin_id=$4,
 origin_order_id=$5,origin_purchase_order_id=$6,origin_invoice_id=$7,origin_service_order_id=$8
 WHERE account_id=$1 AND id=$2
 AND (origin_type,origin_id,origin_order_id,origin_purchase_order_id,origin_invoice_id,origin_service_order_id)
 IS DISTINCT FROM ($3::text,$4::text,$5::bigint,$6::bigint,$7::bigint,$8::bigint)`, r.account, r.row, kind, id, targets[0], targets[1], targets[2], targets[3])
	return err
}

const customerAddress = "cliente,endereco,"

var invoiceFields = columns(
	[]typedField{
		invoiceStatusCodes.integer("status", "situacao"),
		invoiceTypeCodes.column("type", "tipo"),
	},
	text("number:numero series:serie access_key:chaveAcesso"),
	dates("issue_date:dataEmissao expected_date:dataPrevista"),
	text("customer_name:cliente,nome customer_code:cliente,codigo customer_trade_name:cliente,fantasia"),
	one(personTypeCodes.column("customer_person_type", "cliente,tipoPessoa", schemaEnum("BaseContatoModel", "tipoPessoa"))),
	text("customer_tax_id:cliente,cpfCnpj customer_state_registration:cliente,inscricaoEstadual customer_rg:cliente,rg"+
		" customer_phone:cliente,telefone customer_mobile_phone:cliente,celular customer_email:cliente,email"),
	text("customer_address:"+customerAddress+"endereco customer_address_number:"+customerAddress+"numero"+
		" customer_address_complement:"+customerAddress+"complemento customer_address_neighborhood:"+customerAddress+"bairro"+
		" customer_address_municipality:"+customerAddress+"municipio customer_address_postal_code:"+customerAddress+"cep"+
		" customer_address_state_code:"+customerAddress+"uf customer_address_country:"+customerAddress+"pais"),
	text("shipping_address:enderecoEntrega,endereco shipping_address_number:enderecoEntrega,numero"+
		" shipping_address_complement:enderecoEntrega,complemento shipping_address_neighborhood:enderecoEntrega,bairro"+
		" shipping_address_municipality:enderecoEntrega,municipio shipping_address_postal_code:enderecoEntrega,cep"+
		" shipping_address_state_code:enderecoEntrega,uf shipping_address_country:enderecoEntrega,pais"+
		" shipping_address_recipient_name:enderecoEntrega,nomeDestinatario shipping_address_tax_id:enderecoEntrega,cpfCnpj"+
		" shipping_address_person_type:enderecoEntrega,tipoPessoa shipping_address_phone:enderecoEntrega,telefone"+
		" shipping_address_state_registration:enderecoEntrega,inscricaoEstadual"),
	numeric("total_amount:valor product_amount:valorProdutos freight_amount:valorFrete"),
	text("tracking_code:codigoRastreamento tracking_url:urlRastreamento"),
	[]typedField{
		freightPayerCodes.column("freight_payer", "fretePorConta"),
		invoiceOriginTypeCodes.column("origin_type", "origem,tipo").written(customHook),
	},
	integers("volume_count:qtdVolumes"),
	numeric("gross_weight:pesoBruto net_weight:pesoLiquido"),
	text("ecommerce_order_number:ecommerce,numeroPedidoEcommerce sales_channel_order_number:ecommerce,numeroPedidoCanalVenda"),
	detailOnly(
		[]typedField{
			invoicePurposeCodes.integer("purpose", "finalidade"),
			taxRegimeCodes.integer("tax_regime", "regimeTributario", schemaEnum("ObterNotaFiscalModelResponse", "regimeTributario")),
		},
		timestamps("included_at:dataInclusao"),
		numeric("icms_base_amount:baseIcms icms_amount:valorIcms icms_st_base_amount:baseIcmsSt icms_st_amount:valorIcmsSt"+
			" service_amount:valorServicos insurance_amount:valorSeguro other_amount:valorOutras ipi_amount:valorIpi"+
			" issqn_amount:valorIssqn discount_amount:valorDesconto billed_amount:valorFaturado"),
		text("notes:observacoes payment_terms:condicaoPagamento"),
		numeric("total_amount_with_taxes:valorNotaComImpostos deferred_base_amount:valorBaseDiferimento"+
			" destination_icms_share_percentage:percentualICMSPartilhaDestino destination_icms_fcp_total_amount:valorTotalICMSFCPDestino"+
			" returned_ipi_amount:valorIPIDevolvido"),
		text("credit_invoice_type:tipoNotaCredito debit_invoice_type:tipoNotaDebito"),
		numeric("ibs_cbs_base_total_amount:valorTotalBCIBSCBS state_ibs_total_amount:valorTotalIBSUF cbs_total_amount:valorTotalCBS"),
		text("carrier_name:transportador,nome carrier_tax_id:transportador,cpfCnpj carrier_state_registration:transportador,ie"+
			" carrier_address:transportador,endereco carrier_municipality:transportador,municipio carrier_state_code:transportador,uf"),
	),
)

var invoiceItemFields = columns(
	text("code:codigo ncm description:descricao unit:unidade"),
	numeric("quantity:quantidade unit_price_amount:valorUnitario total_amount:valorTotal"),
	detailOnly(numeric("freight_amount:valorFrete total_amount_with_taxes:valorTotalComImpostos")),
	text("cfop transaction_type:naturezaOperacao"),
	detailOnly(
		text("origin:origem gtin packaging_gtin:gtinEmbalagem"),
		one(itemTypeCodes.column("type", "tipo")),
		text("purchase_order_number:numeroPedidoCompra"),
		integers("purchase_order_item_number:numeroItemPedidoCompra"),
		numeric("net_weight:pesoLiq gross_weight:pesoBruto"),
		text("additional_description:infoAdicional notes:obs"),
		numeric("pis_tax_amount:pis,valorImposto icms_tax_amount:icms,valorImposto cofins_tax_amount:cofins,valorImposto"+
			" simple_tax_amount:simples,valorImposto ipi_tax_amount:ipi,valorImposto"),
		text("ibs_cbs_tax_status_code:ibsCbsIs,cstIbsCbs ibs_cbs_tax_class_code:ibsCbsIs,cClassTribIbsCbs"),
		numeric("cbs_tax_amount:ibsCbsIs,valorImpostoCbs state_ibs_tax_amount:ibsCbsIs,valorImpostoIbsUf"),
	),
)

const (
	getInvoiceItem    = "ObterItemNotaFiscalAction"
	getInvoiceMarkers = "ObterMarcadoresNotaFiscalAction"
)

var (
	invoices            = Resource{Name: "invoices", Label: "Invoices", Cadence: cadenceDocuments}
	invoiceItems        = Resource{Name: "invoice_items", Label: "Invoice items"}
	invoiceInstallments = Resource{Name: "invoice_installments"}
)

func invoiceTables() []*Table {
	// A relation that the list does not carry names its detail key only.
	links := []ResourceRelation{
		ref("contact_id", Contacts, "cliente"),
		ref("seller_id", sellers, "vendedor"),
		ref("shipping_method_id", shippingMethods, "idFormaEnvio"),
		ref("freight_method_id", freightMethods, "idFormaFrete"),
		detailRef("intermediary_id", intermediaries, "idIntermediador"),
		detailRef("transaction_type_id", transactionTypes, "idNaturezaOperacao"),
		detailRef("payment_form_id", PaymentForms, "idFormaPagamento"),
		detailRef("payment_channel_id", paymentChannels, "idMeioPagamento"),
		ref("ecommerce_channel_id", ecommerce, "ecommerce"),
	}
	for _, origin := range invoiceOrigins {
		links = append(links, origin.ResourceRelation)
	}
	detail := referenceDetail("ObterNotaFiscalAction")
	detail.PendingDate, detail.Related, detail.StoreRelated = issueDate, invoiceRelatedReads, storeInvoiceRelated
	parent := rel("invoice_id", invoices)
	return []*Table{
		{Resource: invoices, Reference: true, Relations: links, typedFields: invoiceFields,
			Collections: []Collection{
				{Child: invoiceInstallments, path: "parcelas", IDIsData: true},
				integratedPaymentCollection(invoiceIntegratedPayments),
			},
			ListOperation: "ListarNotasFiscaisAction", Detail: detail, onRecord: true, hook: storeInvoice,
			MarkerOperation: getInvoiceMarkers, StoreMarkers: storeInvoiceMarkers},
		{Resource: invoiceItems, Parent: invoices, typedFields: invoiceItemFields,
			Relations: relations(parent, catalogueRefs("idProduto")), Detail: DetailPolicy{Operation: getInvoiceItem}},
		{Resource: invoiceInstallments, Key: KeyPosition, Parent: invoices, rows: unscopedKey, invalid: telemetry.NewCause("invalid invoice collection entry"),
			typedFields: columns(integers("days:dias"), dates("date:data"), numeric("amount:valor"), text("notes:observacoes")),
			Relations: []ResourceRelation{parent,
				detailRef("payment_form_id", PaymentForms, "idFormaPagamento"), detailRef("payment_channel_id", paymentChannels, "idMeioPagamento")}},
	}
}

// storeInvoiceMarkers stores the answer of the marker route.
func storeInvoiceMarkers(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	return storeInvoiceMarkerArray(ctx, tx, account, id, revision, body, authoritativeObservation)
}

func storeInvoiceMarkerArray(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, source observationSource) error {
	// A null or empty body is no observation, so the stored markers stay.
	if noObservation(body) {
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
	invoice, err := decodeObject(body, telemetry.NewCause("invalid invoice"))
	if err != nil {
		return nil, err
	}
	items, err := invoiceItemRows(invoice)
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
	parent, err := currentRow(ctx, tx, invoices, account, id, parentRevision)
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
