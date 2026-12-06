package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

func invoiceObservation(body []byte) (fields, []invoiceItem, error) {
	invoice, err := decodeObject(body, telemetry.NewCause("invalid invoice"))
	if err != nil {
		return nil, nil, err
	}
	bodies, err := invoice.collection("itens")
	if err != nil {
		return nil, nil, err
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
			return nil, nil, telemetry.NewCause("invalid invoice item")
		}
		if raw := item["idItem"]; raw != nil && (json.Unmarshal(raw, &id) != nil || id < 0) {
			return nil, nil, telemetry.NewCause("invalid invoice item ID")
		}
		if id > 0 && seen[id] {
			return nil, nil, telemetry.NewCause("repeated invoice item ID")
		}
		seen[id] = id > 0
		items = append(items, invoiceItem{id, body, item["idProduto"]})
	}
	return invoice, items, nil
}

func storeInvoiceObservation(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, detail bool) error {
	parent, err := currentInvoice(ctx, tx, account, id, revision)
	if err != nil || parent == 0 {
		return err
	}
	invoice, items, err := invoiceObservation(body)
	if err != nil {
		return err
	}
	if err := storeInvoiceOrigin(ctx, tx, account, parent, id, revision, invoice["origem"]); err != nil {
		return err
	}
	var columns []string
	args := []any{account, parent}
	for _, ref := range invoiceReferences {
		if (!detail && !ref.list) || invoice[ref.key] == nil {
			continue
		}
		value, err := olistReference(invoice[ref.key])
		if err != nil {
			return err
		}
		target, err := StoreReference(ctx, tx, account, ref.Target.Name, revision, value, false)
		if err != nil {
			return err
		}
		args = append(args, target)
		columns = append(columns, fmt.Sprintf("%s=$%d", ref.Column, len(args)))
	}
	if len(columns) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE replica.invoices SET `+strings.Join(columns, ",")+` WHERE account_id=$1 AND id=$2`, args...); err != nil {
			return err
		}
	}
	if raw := invoice["marcadores"]; raw != nil && string(raw) != "null" {
		// The contract documents markers in the detail only.
		if err := storeInvoiceMarkerArray(ctx, tx, account, id, revision, raw, detailSource(detail)); err != nil {
			return err
		}
	}
	if items != nil {
		if err := storeInvoiceItems(ctx, tx, account, parent, revision, items, detail); err != nil {
			return err
		}
	}
	if detail {
		if err := storeInvoiceInstallments(ctx, tx, account, parent, revision, invoice["parcelas"]); err != nil {
			return err
		}
		if err := invoices.storeIntegratedPayments(ctx, tx, account, id, revision, invoice); err != nil {
			return err
		}
	}
	return nil
}

func storeInvoiceItems(ctx context.Context, tx Tx, account string, parent, revision int64, items []invoiceItem, detail bool) error {
	typed := invoiceItems.typedProjection(false, "p", "raw")
	for ordinal, item := range items {
		productRef, err := olistReference(item.product)
		if err != nil {
			return err
		}
		link, err := storeCatalogueReference(ctx, tx, account, revision, productRef, "")
		if err != nil {
			return err
		}
		var id *int64
		conflict := "(invoice_id,ordinal) WHERE olist_id IS NULL"
		if item.id > 0 {
			id = &item.id
			conflict = "(account_id,olist_id)"
		}
		_, err = tx.Exec(ctx, `INSERT INTO replica.invoice_items AS p
 (account_id,invoice_id,olist_id,ordinal,raw,revision,product_id,service_id`+typed.columns+`)
 SELECT $1,$2,$3,$4,r,$6,$7,$8`+typed.values+` FROM (SELECT $5::jsonb r) item
 ON CONFLICT `+conflict+` DO UPDATE SET
 ordinal=excluded.ordinal,
 raw=CASE WHEN p.detail_loaded AND p.deleted_at IS NULL THEN p.raw ELSE excluded.raw END,
 detail_loaded=p.detail_loaded AND p.deleted_at IS NULL,
 revision=excluded.revision,synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0`+
			","+catalogueAssignment("p", "raw", "idProduto")+typed.assignments+`
 WHERE p.invoice_id=excluded.invoice_id AND replica.observation_is_current(p.revision,excluded.revision,NULL,NULL)`,
			account, parent, id, ordinal, item.body, revision, link.product, link.service)
		if err != nil {
			return err
		}
	}
	if !detail {
		return nil
	}
	return retireInvoiceChildren(ctx, tx, account, parent, revision, invoiceItems)
}

// retireInvoiceChildren deletes the rows that an invoice detail omits. The
// upserts give every row that the detail carries its revision, so no key list is
// needed.
func retireInvoiceChildren(ctx context.Context, tx Tx, account string, parent, revision int64, child Resource) error {
	return retireChildren(ctx, tx, child, "invoice_id", "id", account, parent, revision, []int64{}, authoritativeObservation, nil)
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
	typed := invoiceItems.typedProjection(true, "p", "raw")
	_, err = tx.Exec(ctx, `UPDATE replica.invoice_items p SET raw=r,revision=$4,
 detail_loaded=true,synced_at=statement_timestamp(),product_id=CASE WHEN r ? 'idProduto' THEN $6 ELSE p.product_id END,
 service_id=CASE WHEN r ? 'idProduto' THEN $7 ELSE p.service_id END`+typed.observedAssignments+`
 FROM (SELECT $3::jsonb r) item WHERE p.account_id=$1 AND p.olist_id=$2 AND p.invoice_id=$5
 AND p.deleted_at IS NULL AND replica.observation_is_current(p.revision,$4,NULL,NULL)`, account, id, body, revision, parent, link.product, link.service)
	return err
}

var storeInvoiceInstallment = invoiceInstallments.ordinalRow(telemetry.NewCause("invalid invoice collection entry"), unscopedKey,
	plainLink("payment_form_id", "idFormaPagamento", PaymentForms), plainLink("payment_channel_id", "idMeioPagamento", paymentChannels))

// storeInvoiceInstallments replaces the installments that an invoice detail
// carries. A null or absent field keeps the stored rows.
func storeInvoiceInstallments(ctx context.Context, tx Tx, account string, parent, revision int64, raw json.RawMessage) error {
	rows, err := collectionOf(raw, nil)
	if err != nil || !rows.Present() {
		return err
	}
	for ordinal, body := range rows.Rows() {
		if _, err := storeInvoiceInstallment(ctx, tx, account, parent, int64(ordinal), revision, body); err != nil {
			return err
		}
	}
	return retireInvoiceChildren(ctx, tx, account, parent, revision, invoiceInstallments)
}

type invoiceOrigin struct {
	ResourceRelation
	kind  string
	store func(context.Context, Tx, string, Resource, int64, decoded.Reference) (*int64, error)
}

const invoiceOriginScope = schemaProperties + "NotaFiscalOrigemModelResponse/properties/tipo"

func storeInvoiceReference(ctx context.Context, tx Tx, account string, resource Resource, revision int64, value decoded.Reference) (*int64, error) {
	return StoreReference(ctx, tx, account, resource.Name, revision, value, false)
}

var invoiceOrigins = []invoiceOrigin{
	{ResourceRelation{"origin_order_id", Orders}, "venda", storeDocumentReference},
	{ResourceRelation{"origin_purchase_order_id", PurchaseOrders}, "pedido_compra", storeDocumentReference},
	{ResourceRelation{"origin_invoice_id", invoices}, "notafiscal", storeInvoiceReference},
	{ResourceRelation{"origin_service_order_id", ServiceOrders}, "ordemservico", storeDocumentReference},
}

// invoiceOriginValues replaces the complete origin when it is observed.
func invoiceOriginValues(raw json.RawMessage, kind, id *string) (*string, *string, error) {
	if raw == nil {
		return kind, id, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil, nil
	}
	kind, id = nil, nil
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, nil, telemetry.NewCause("invalid invoice origin")
	}
	for _, field := range []struct {
		key    string
		target **string
	}{{"tipo", &kind}, {"id", &id}} {
		value, present := object[field.key]
		if !present {
			continue
		}
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			*field.target = nil
			continue
		}
		var text string
		if json.Unmarshal(value, &text) != nil {
			var number json.Number
			if json.Unmarshal(value, &number) != nil {
				return nil, nil, telemetry.NewCause("invalid invoice origin field")
			}
			text = number.String()
		}
		*field.target = &text
	}
	return kind, id, nil
}

func storeInvoiceOrigin(ctx context.Context, tx Tx, account string, parent, invoiceID, revision int64, raw json.RawMessage) error {
	if raw == nil {
		return nil
	}
	kind, id, err := invoiceOriginValues(raw, nil, nil)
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
				if *kind != origin.kind || origin.Target == invoices && parsed == invoiceID {
					continue
				}
				value, err := decoded.ReferenceOf([]byte(strconv.FormatInt(parsed, 10)))
				if err != nil {
					return err
				}
				targets[i], err = origin.store(ctx, tx, account, origin.Target, revision, value)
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
 IS DISTINCT FROM ($3::text,$4::text,$5::bigint,$6::bigint,$7::bigint,$8::bigint)`, account, parent, kind, id, targets[0], targets[1], targets[2], targets[3])
	return err
}

var invoiceFields = []typedField{
	invoiceStatusCodes.integerField(typedField{column: "status", detailPath: "situacao", enum: schemaProperties + "BaseNotaFiscalModel/properties/situacao"}),
	invoiceTypeCodes.textField(typedField{column: "type", detailPath: "tipo", enum: schemaProperties + "BaseNotaFiscalModel/properties/tipo"}),
	{column: "number", detailPath: "numero"},
	{column: "series", detailPath: "serie"},
	{column: "access_key", detailPath: "chaveAcesso"},
	{column: "issue_date", detailPath: "dataEmissao", cast: "date"},
	{column: "expected_date", detailPath: "dataPrevista", cast: "date"},
	{column: "customer_name", detailPath: "cliente,nome"},
	{column: "customer_code", detailPath: "cliente,codigo"},
	{column: "customer_trade_name", detailPath: "cliente,fantasia"},
	personTypeCodes.textField(typedField{column: "customer_person_type", detailPath: "cliente,tipoPessoa", enum: schemaProperties + "BaseContatoModel/properties/tipoPessoa"}),
	{column: "customer_tax_id", detailPath: "cliente,cpfCnpj"},
	{column: "customer_state_registration", detailPath: "cliente,inscricaoEstadual"},
	{column: "customer_rg", detailPath: "cliente,rg"},
	{column: "customer_phone", detailPath: "cliente,telefone"},
	{column: "customer_mobile_phone", detailPath: "cliente,celular"},
	{column: "customer_email", detailPath: "cliente,email"},
	{column: "customer_address", detailPath: "cliente,endereco,endereco"},
	{column: "customer_address_number", detailPath: "cliente,endereco,numero"},
	{column: "customer_address_complement", detailPath: "cliente,endereco,complemento"},
	{column: "customer_address_neighborhood", detailPath: "cliente,endereco,bairro"},
	{column: "customer_address_municipality", detailPath: "cliente,endereco,municipio"},
	{column: "customer_address_postal_code", detailPath: "cliente,endereco,cep"},
	{column: "customer_address_state_code", detailPath: "cliente,endereco,uf"},
	{column: "customer_address_country", detailPath: "cliente,endereco,pais"},
	{column: "shipping_address", detailPath: "enderecoEntrega,endereco"},
	{column: "shipping_address_number", detailPath: "enderecoEntrega,numero"},
	{column: "shipping_address_complement", detailPath: "enderecoEntrega,complemento"},
	{column: "shipping_address_neighborhood", detailPath: "enderecoEntrega,bairro"},
	{column: "shipping_address_municipality", detailPath: "enderecoEntrega,municipio"},
	{column: "shipping_address_postal_code", detailPath: "enderecoEntrega,cep"},
	{column: "shipping_address_state_code", detailPath: "enderecoEntrega,uf"},
	{column: "shipping_address_country", detailPath: "enderecoEntrega,pais"},
	{column: "shipping_address_recipient_name", detailPath: "enderecoEntrega,nomeDestinatario"},
	{column: "shipping_address_tax_id", detailPath: "enderecoEntrega,cpfCnpj"},
	{column: "shipping_address_person_type", detailPath: "enderecoEntrega,tipoPessoa"},
	{column: "shipping_address_phone", detailPath: "enderecoEntrega,telefone"},
	{column: "shipping_address_state_registration", detailPath: "enderecoEntrega,inscricaoEstadual"},
	{column: "total_amount", detailPath: "valor", cast: "numeric"},
	{column: "product_amount", detailPath: "valorProdutos", cast: "numeric"},
	{column: "freight_amount", detailPath: "valorFrete", cast: "numeric"},
	{column: "tracking_code", detailPath: "codigoRastreamento"},
	{column: "tracking_url", detailPath: "urlRastreamento"},
	freightPayerCodes.textField(typedField{column: "freight_payer", detailPath: "fretePorConta"}),
	invoiceOriginTypeCodes.field(typedField{column: "origin_type", detailPath: "origem,tipo", customEnum: true}),
	{column: "volume_count", detailPath: "qtdVolumes", cast: "bigint"},
	{column: "gross_weight", detailPath: "pesoBruto", cast: "numeric"},
	{column: "net_weight", detailPath: "pesoLiquido", cast: "numeric"},
	{column: "ecommerce_order_number", detailPath: "ecommerce,numeroPedidoEcommerce"},
	{column: "sales_channel_order_number", detailPath: "ecommerce,numeroPedidoCanalVenda"},
	invoicePurposeCodes.integerField(typedField{column: "purpose", detailPath: "finalidade", detailOnly: true, enum: schemaProperties + "ObterNotaFiscalModelResponse/properties/finalidade"}),
	taxRegimeCodes.integerField(typedField{column: "tax_regime", detailPath: "regimeTributario", detailOnly: true, enum: schemaProperties + "ObterNotaFiscalModelResponse/properties/regimeTributario"}),
	{column: "included_at", detailPath: "dataInclusao", detailOnly: true, transform: invoiceTimestamp},
	{column: "icms_base_amount", detailPath: "baseIcms", cast: "numeric", detailOnly: true},
	{column: "icms_amount", detailPath: "valorIcms", cast: "numeric", detailOnly: true},
	{column: "icms_st_base_amount", detailPath: "baseIcmsSt", cast: "numeric", detailOnly: true},
	{column: "icms_st_amount", detailPath: "valorIcmsSt", cast: "numeric", detailOnly: true},
	{column: "service_amount", detailPath: "valorServicos", cast: "numeric", detailOnly: true},
	{column: "insurance_amount", detailPath: "valorSeguro", cast: "numeric", detailOnly: true},
	{column: "other_amount", detailPath: "valorOutras", cast: "numeric", detailOnly: true},
	{column: "ipi_amount", detailPath: "valorIpi", cast: "numeric", detailOnly: true},
	{column: "issqn_amount", detailPath: "valorIssqn", cast: "numeric", detailOnly: true},
	{column: "discount_amount", detailPath: "valorDesconto", cast: "numeric", detailOnly: true},
	{column: "billed_amount", detailPath: "valorFaturado", cast: "numeric", detailOnly: true},
	{column: "notes", detailPath: "observacoes", detailOnly: true},
	{column: "payment_terms", detailPath: "condicaoPagamento", detailOnly: true},
	{column: "total_amount_with_taxes", detailPath: "valorNotaComImpostos", cast: "numeric", detailOnly: true},
	{column: "deferred_base_amount", detailPath: "valorBaseDiferimento", cast: "numeric", detailOnly: true},
	{column: "destination_icms_share_percentage", detailPath: "percentualICMSPartilhaDestino", cast: "numeric", detailOnly: true},
	{column: "destination_icms_fcp_total_amount", detailPath: "valorTotalICMSFCPDestino", cast: "numeric", detailOnly: true},
	{column: "returned_ipi_amount", detailPath: "valorIPIDevolvido", cast: "numeric", detailOnly: true},
	{column: "credit_invoice_type", detailPath: "tipoNotaCredito", detailOnly: true},
	{column: "debit_invoice_type", detailPath: "tipoNotaDebito", detailOnly: true},
	{column: "ibs_cbs_base_total_amount", detailPath: "valorTotalBCIBSCBS", cast: "numeric", detailOnly: true},
	{column: "state_ibs_total_amount", detailPath: "valorTotalIBSUF", cast: "numeric", detailOnly: true},
	{column: "cbs_total_amount", detailPath: "valorTotalCBS", cast: "numeric", detailOnly: true},
	{column: "carrier_name", detailPath: "transportador,nome", detailOnly: true},
	{column: "carrier_tax_id", detailPath: "transportador,cpfCnpj", detailOnly: true},
	{column: "carrier_state_registration", detailPath: "transportador,ie", detailOnly: true},
	{column: "carrier_address", detailPath: "transportador,endereco", detailOnly: true},
	{column: "carrier_municipality", detailPath: "transportador,municipio", detailOnly: true},
	{column: "carrier_state_code", detailPath: "transportador,uf", detailOnly: true},
}

var invoiceItemFields = []typedField{
	{column: "code", detailPath: "codigo"},
	{column: "ncm", detailPath: "ncm"},
	{column: "description", detailPath: "descricao"},
	{column: "unit", detailPath: "unidade"},
	{column: "quantity", detailPath: "quantidade", cast: "numeric"},
	{column: "unit_price_amount", detailPath: "valorUnitario", cast: "numeric"},
	{column: "total_amount", detailPath: "valorTotal", cast: "numeric"},
	{column: "freight_amount", detailPath: "valorFrete", cast: "numeric", detailOnly: true},
	{column: "total_amount_with_taxes", detailPath: "valorTotalComImpostos", cast: "numeric", detailOnly: true},
	{column: "cfop", detailPath: "cfop"},
	{column: "transaction_type", detailPath: "naturezaOperacao"},
	{column: "origin", detailPath: "origem", detailOnly: true},
	{column: "gtin", detailPath: "gtin", detailOnly: true},
	{column: "packaging_gtin", detailPath: "gtinEmbalagem", detailOnly: true},
	itemTypeCodes.textField(typedField{column: "type", detailPath: "tipo", detailOnly: true, enum: schemaProperties + "ObterItemNotaFiscalModelResponse/properties/tipo"}),
	{column: "purchase_order_number", detailPath: "numeroPedidoCompra", detailOnly: true},
	{column: "purchase_order_item_number", detailPath: "numeroItemPedidoCompra", cast: "bigint", detailOnly: true},
	{column: "net_weight", detailPath: "pesoLiq", cast: "numeric", detailOnly: true},
	{column: "gross_weight", detailPath: "pesoBruto", cast: "numeric", detailOnly: true},
	{column: "additional_description", detailPath: "infoAdicional", detailOnly: true},
	{column: "notes", detailPath: "obs", detailOnly: true},
	{column: "pis_tax_amount", detailPath: "pis,valorImposto", cast: "numeric", detailOnly: true},
	{column: "icms_tax_amount", detailPath: "icms,valorImposto", cast: "numeric", detailOnly: true},
	{column: "cofins_tax_amount", detailPath: "cofins,valorImposto", cast: "numeric", detailOnly: true},
	{column: "simple_tax_amount", detailPath: "simples,valorImposto", cast: "numeric", detailOnly: true},
	{column: "ipi_tax_amount", detailPath: "ipi,valorImposto", cast: "numeric", detailOnly: true},
	{column: "ibs_cbs_tax_status_code", detailPath: "ibsCbsIs,cstIbsCbs", detailOnly: true},
	{column: "ibs_cbs_tax_class_code", detailPath: "ibsCbsIs,cClassTribIbsCbs", detailOnly: true},
	{column: "cbs_tax_amount", detailPath: "ibsCbsIs,valorImpostoCbs", cast: "numeric", detailOnly: true},
	{column: "state_ibs_tax_amount", detailPath: "ibsCbsIs,valorImpostoIbsUf", cast: "numeric", detailOnly: true},
}

const (
	getInvoiceItem    = "ObterItemNotaFiscalAction"
	getInvoiceMarkers = "ObterMarcadoresNotaFiscalAction"
)

var (
	invoices     = Resource{Name: "invoices", Label: "Invoices", Cadence: cadenceDocuments}
	invoiceItems = Resource{Name: "invoice_items", Label: "Invoice items"}

	invoiceInstallments = Resource{Name: "invoice_installments"}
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
	{ResourceRelation{"payment_form_id", PaymentForms}, "idFormaPagamento", false},
	{ResourceRelation{"payment_channel_id", paymentChannels}, "idMeioPagamento", false},
	{ResourceRelation{"ecommerce_channel_id", ecommerce}, "ecommerce", true},
}

func invoiceSpecs() []ResourceSpec {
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
			Collections:   []Collection{integratedPaymentCollection(invoiceIntegratedPayments)},
			ListOperation: "ListarNotasFiscaisAction", DecodePage: decodeReferencePage, StorePage: storeInvoicePage,
			MarkerOperation: getInvoiceMarkers, StoreMarkers: storeInvoiceMarkers, onReferenceDetail: storeInvoiceDetailFields,
			Detail: DetailPolicy{Operation: "ObterNotaFiscalAction", PendingPredicate: detailPending,
				PendingDate: issueDate, MissingFields: ",detail_loaded=false", Store: invoices.StoreReferenceDetail,
				Related: invoiceRelatedReads, StoreRelated: storeInvoiceRelated}},
		{Resource: invoiceItems, Parent: invoices, typedFields: invoiceItemFields,
			Relations: []ResourceRelation{{"invoice_id", invoices}, {"product_id", Products}, {"service_id", Services}},
			Detail:    DetailPolicy{Operation: getInvoiceItem}},
	}
	return append(specs, ResourceSpec{Resource: invoiceInstallments, Parent: invoices, typedFields: []typedField{
		{column: "days", detailPath: "dias", cast: "bigint"},
		{column: "date", detailPath: "data", cast: "date"},
		{column: "amount", detailPath: "valor", cast: "numeric"},
		{column: "notes", detailPath: "observacoes"},
	}, Relations: []ResourceRelation{{"invoice_id", invoices}, {"payment_form_id", PaymentForms}, {"payment_channel_id", paymentChannels}}})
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
