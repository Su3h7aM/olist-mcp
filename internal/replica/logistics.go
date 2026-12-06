package replica

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListShipments      = "ListarAgrupamentosAction"
	GetShipment        = "ObterAgrupamentoAction"
	packagingTypeScope = schemaProperties + "EmbalagemResponseModel/properties/tipo"
)

var (
	shipments        = Resource{Name: "shipments", Label: "Shipments", Cadence: cadenceDocuments}
	shipmentPackages = Resource{Name: "shipment_packages"}
)

var shipmentFields = []typedField{
	{column: "identification", detailPath: "identificacao"},
	{column: "date", cast: "date", detailPath: "data"},
	{column: "object_count", cast: "numeric", listPath: "quantidadeObjetos", listOnly: true},
}

var shipmentPackageFields = []typedField{
	{column: "date", cast: "date", detailPath: "data"},
	{column: "status", detailPath: "situacao"},
	{column: "object_type", detailPath: "tipoObjeto"},
	// The contract gives no zone for this local Olist date-time.
	{column: "issued_at", detailPath: "dataEmissao", transform: invoiceTimestamp},
	// Packaging has no readable Olist target, so its identity is data.
	{column: "packaging_id", cast: "bigint", detailPath: "volume,embalagem,id"},
	packagingTypeCodes.integerField(typedField{column: "packaging_type", detailPath: "volume,embalagem,tipo", enum: packagingTypeScope}),
	{column: "packaging_description", detailPath: "volume,embalagem,descricao"},
	{column: "width", cast: "numeric", detailPath: "volume,largura"},
	{column: "height", cast: "numeric", detailPath: "volume,altura"},
	{column: "length", cast: "numeric", detailPath: "volume,comprimento"},
	{column: "diameter", cast: "numeric", detailPath: "volume,diametro"},
	{column: "gross_weight", cast: "numeric", detailPath: "volume,pesoBruto"},
	{column: "volume_count", cast: "numeric", detailPath: "volume,quantidadeVolumes"},
	{column: "tracking_code", detailPath: "logistica,codigoRastreio"},
	{column: "tracking_url", detailPath: "logistica,urlRastreio"},
	{column: "has_declared_value", cast: "boolean", detailPath: "logistica,possuiValorDeclarado"},
	{column: "declared_amount", cast: "numeric", detailPath: "logistica,valorDeclarado"},
	{column: "has_delivery_receipt", cast: "boolean", detailPath: "logistica,possuiAvisoRecebimento"},
}

func shipmentSpecs() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: shipments, typedFields: shipmentFields,
			ListOperation: ListShipments, DecodePage: shipmentDoc.decodePage, StorePage: shipmentDoc.storeList,
			Detail: DetailPolicy{
				Operation: GetShipment, PendingPredicate: detailPending,
				Dependencies: shipmentDependencies,
				Store:        shipmentDoc.storeDetail, Related: shipmentRelatedReads, StoreRelated: storeShipmentRelated,
			},
			Relations: []ResourceRelation{{"shipping_method_id", shippingMethods}},
		},
		{
			Resource: shipmentPackages, Parent: shipments, typedFields: shipmentPackageFields,
			Relations: []ResourceRelation{
				{"shipment_id", shipments}, {"order_id", Orders}, {"invoice_id", invoices},
				{"contact_id", Contacts}, {"freight_method_id", freightMethods}, {"carrier_contact_id", Contacts},
			},
		},
	}
}

var shipmentRecord = identifier(telemetry.NewCause("invalid shipment identity"))

var shipmentDoc = (&document{Resource: shipments, identify: identifier(telemetry.NewCause("invalid shipment identity")),
	badDetail:   telemetry.NewCause("invalid shipment detail"),
	refs:        []docRef{{column: "shipping_method_id", target: shippingMethods, list: "formaEnvio", optional: true}},
	afterDetail: storeShipmentPackages}).init()

func storeShipmentPackages(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	packages, err := item.collection("expedicoes")
	if err != nil || !packages.Present() {
		// A detail without the packages keeps the stored rows.
		return err
	}
	return shipmentPackages.storeChildPage(ctx, tx, account, id, revision, revision, ListPage{Items: packages.Rows()}, true,
		childCollection{detail: true, source: authoritativeObservation, identify: shipmentPackageRecord, observe: storeShipmentPackageLinks})
}

func shipmentPackageRecord(body []byte) (fields, int64, error) {
	item, id, err := shipmentRecord(body)
	if err != nil {
		return nil, 0, err
	}
	if _, err := shipmentPackageReferences(item); err != nil {
		return nil, 0, err
	}
	return item, id, nil
}

func shipmentPackageReferences(item fields) ([]reference, error) {
	logistics := item.nested("logistica")
	raws := []struct {
		column, resource string
		raw              json.RawMessage
	}{
		{"order_id", Orders.Name, item["venda"]},
		{"invoice_id", invoices.Name, item["notaFiscal"]},
		{"contact_id", Contacts.Name, item["destinatario"]},
		{"freight_method_id", freightMethods.Name, logistics["formaFrete"]},
		{"carrier_contact_id", Contacts.Name, logistics["transportador"]},
	}
	refs := make([]reference, 0, len(raws))
	for _, raw := range raws {
		ref, err := referenceOf(raw.column, raw.resource, raw.raw)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

func storeShipmentPackageLinks(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	sale, err := olistReference(item["venda"])
	if err != nil {
		return err
	}
	order, err := storeShipmentOrderSummary(ctx, tx, account, revision, sale)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE `+shipmentPackages.Table()+` AS p SET `+assignObserved("order_id", "raw", "'{venda}'", "$2", "p", "")+` WHERE id=$1`, id, order); err != nil {
		return err
	}
	if err := storePayloadLinks(ctx, tx, shipmentPackages, account, id, revision, item, []payloadRelation{
		{ResourceRelation{"invoice_id", invoices}, "notaFiscal", false},
		{ResourceRelation{"contact_id", Contacts}, "destinatario", false},
	}); err != nil {
		return err
	}
	logistics := item.nested("logistica")
	return storePayloadLinks(ctx, tx, shipmentPackages, account, id, revision, logistics, []payloadRelation{
		{ResourceRelation{"freight_method_id", freightMethods}, "formaFrete", false},
		{ResourceRelation{"carrier_contact_id", Contacts}, "transportador", false},
	})
}

// An order has a full resource schema, not the generic reference schema. Keep
// its embedded identity so the foreign key is valid; the related stage loads
// the full order when Olist permits it.
func storeShipmentOrderSummary(ctx context.Context, tx Tx, account string, revision int64, value decoded.Reference) (*int64, error) {
	return storeDocumentReference(ctx, tx, account, Orders, revision, value)
}

func storeDocumentReference(ctx context.Context, tx Tx, account string, resource Resource, revision int64, value decoded.Reference) (*int64, error) {
	id := value.ID()
	if id <= 0 {
		return nil, nil
	}
	var localID int64
	err := tx.QueryRow(ctx, `INSERT INTO `+resource.Table()+` AS o (account_id,olist_id,reference_item,revision,detail_pending)
 VALUES ($1,$2,$3,$4,true)
 ON CONFLICT (account_id,olist_id) DO NOTHING
 RETURNING id`, account, id, value.Body(), revision).Scan(&localID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT id FROM `+resource.Table()+` WHERE account_id=$1 AND olist_id=$2`, account, id).Scan(&localID)
	}
	return &localID, err
}

func shipmentDependencies(body []byte) ([]Dependency, error) {
	item, _, err := shipmentRecord(body)
	if err != nil {
		return nil, err
	}
	packages, err := item.collection("expedicoes")
	if err != nil {
		return nil, err
	}
	method, err := olistReference(item["formaEnvio"])
	if err != nil {
		return nil, err
	}
	refs := []reference{{column: "shipping_method_id", resource: shippingMethods.Name, value: method}}
	for _, body := range packages.Rows() {
		packageItem, _, err := shipmentPackageRecord(body)
		if err != nil {
			return nil, err
		}
		packageRefs, err := shipmentPackageReferences(packageItem)
		if err != nil {
			return nil, err
		}
		refs = append(refs, packageRefs...)
	}
	var deps []Dependency
	seen := make(map[Dependency]bool)
	for _, ref := range refs {
		dep := Dependency{Resource: ref.resource, ID: ref.value.ID()}
		if ref.resource == Orders.Name {
			// Orders use the related stage because their table is not a generic
			// reference table.
			continue
		}
		if dep.ID > 0 && !seen[dep] {
			seen[dep] = true
			deps = append(deps, dep)
		}
	}
	return deps, nil
}

func shipmentRelatedReads(_ int64, body []byte) ([]RelatedRead, error) {
	item, _, err := shipmentRecord(body)
	if err != nil {
		return nil, err
	}
	packages, err := item.collection("expedicoes")
	if err != nil {
		return nil, err
	}
	seen := make(map[int64]bool)
	var reads []RelatedRead
	for _, body := range packages.Rows() {
		packageItem, _, err := shipmentPackageRecord(body)
		if err != nil {
			return nil, err
		}
		sale, err := olistReference(packageItem["venda"])
		if err != nil {
			return nil, err
		}
		id := sale.ID()
		if id > 0 && !seen[id] {
			seen[id] = true
			reads = append(reads, RelatedRead{Resource: Orders.Name, Operation: GetOrder, PathIDs: map[string]int64{"idPedido": id}})
		}
	}
	return reads, nil
}

func storeShipmentRelated(ctx context.Context, tx Tx, account string, _, _ int64, read RelatedRead, revision int64, body []byte) error {
	if read.Operation != GetOrder {
		return telemetry.NewCause("unknown shipment related operation")
	}
	return StoreOrderDetail(ctx, tx, account, read.PathIDs["idPedido"], revision, body)
}

// Parity group N, picking part: one list and one detail that carries the items.
const (
	ListPickingOrders = "ListarSeparacaoAction"
	GetPickingOrder   = "ObterSeparacaoAction"

	pickingListStatusScope   = schemaProperties + "ListagemSeparacaoResponseModel/properties/situacao"
	pickingDetailStatusScope = schemaProperties + "ObterSeparacaoResponseModel/properties/situacao"
	pickingCheckoutScope     = schemaProperties + "ObterSeparacaoResponseModel/properties/situacaoCheckout"
)

var (
	PickingOrders     = Resource{Name: "picking_orders", Label: "Picking orders", Cadence: cadenceDocuments}
	pickingOrderItems = Resource{Name: "picking_order_items"}
)

var picking = (&document{Resource: PickingOrders, identify: identifier(telemetry.NewCause("invalid picking order identity")),
	badDetail: telemetry.NewCause("invalid picking order detail"),
	refs: []docRef{
		{column: "contact_id", target: Contacts, list: "cliente"},
		{column: "order_id", target: Orders, list: "venda"},
		{column: "invoice_id", target: invoices, list: "notaFiscal"},
		{column: "shipping_method_id", target: shippingMethods, list: "formaEnvio"},
		{column: "ecommerce_channel_id", target: ecommerce, list: "ecommerce"},
		{column: "user_id", target: users, detail: "idUsuarioEmbalador"},
	},
	afterDetail: storePickingItems}).init()

var pickingOrderTypedFields = []typedField{
	pickingStatusCodes.integerField(typedField{column: "status", detailPath: "situacao", enum: pickingDetailStatusScope, listEnum: pickingListStatusScope}),
	pickingCheckoutCodes.integerField(typedField{column: "checkout_status", detailPath: "situacaoCheckout", detailOnly: true, enum: pickingCheckoutScope}),
	{column: "freight_method", detailPath: "formaFrete", detailOnly: true},
	{column: "source_object", detailPath: "objOrigem", detailOnly: true},
	{column: "source_status", cast: "bigint", detailPath: "situacaoOrigem", detailOnly: true},
	{column: "volumes", detailPath: "volumes", detailOnly: true},
	{column: "created_at", detailPath: "dataCriacao", transform: invoiceTimestamp},
	{column: "separated_at", detailPath: "dataSeparacao", transform: invoiceTimestamp},
	{column: "checkout_at", detailPath: "dataCheckout", transform: invoiceTimestamp},
	{column: "issue_date", cast: "date", detailPath: "dataEmissao", listOnly: true},
	{column: "linked_source_id", cast: "bigint", detailPath: "idOrigemVinc", listOnly: true},
	{column: "linked_source_object", detailPath: "objOrigemVinc", listOnly: true},
	{column: "sales_channel_order_number", detailPath: "ecommerce,numeroPedidoCanalVenda"},
}

var pickingItemTypedFields = []typedField{
	{column: "quantity", cast: "numeric", detailPath: "quantidade"},
	{column: "unit", detailPath: "unidade"},
	{column: "location", detailPath: "localizacao"},
	{column: "additional_description", detailPath: "infoAdicional"},
}

func pickingSpecs() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: PickingOrders, typedFields: pickingOrderTypedFields,
			ListOperation: ListPickingOrders, DecodePage: picking.decodePage, StorePage: picking.storeList,
			Detail: DetailPolicy{
				Operation: GetPickingOrder, PendingPredicate: detailPending,
				PendingDate: createdAt,
				Store:       picking.storeDetail,
			},
			Relations: []ResourceRelation{
				{"contact_id", Contacts}, {"order_id", Orders}, {"invoice_id", invoices},
				{"shipping_method_id", shippingMethods}, {"ecommerce_channel_id", ecommerce},
				{"user_id", users},
			},
		},
		{
			Resource: pickingOrderItems, Parent: PickingOrders, typedFields: pickingItemTypedFields,
			// The parent relation comes first: ParentColumn names it (D0073).
			Relations: []ResourceRelation{{"picking_order_id", PickingOrders}, {"product_id", Products}, {"service_id", Services}},
		},
	}
}

func storePickingItems(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	rows, err := item.collection("itens")
	if err != nil || !rows.Present() {
		// A detail without the items keeps the stored rows.
		return err
	}
	return pickingOrderItems.replaceChildLinks(ctx, tx, account, id, revision, revision, rows.Rows(), authoritativeObservation,
		storePickingOrderItem)
}

var storePickingOrderItem = pickingOrderItems.ordinalRow(telemetry.NewCause("invalid picking order item"), observedRow, catalogueRow("produto"))
