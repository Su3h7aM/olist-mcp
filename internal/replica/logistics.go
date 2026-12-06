package replica

import (
	"context"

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

var shipmentRecord = identifier(telemetry.NewCause("invalid shipment identity"))

func shipmentTables() []*Table {
	t := &Table{
		Resource: shipments,
		typedFields: columns(text("identification:identificacao"), dates("date:data"),
			[]typedField{{column: "object_count", cast: "numeric", listPath: "quantidadeObjetos", listOnly: true}}),
		Relations: []ResourceRelation{ref("shipping_method_id", shippingMethods, "formaEnvio").optionalInList()},
		// A detail without the packages keeps the stored rows.
		Collections: []Collection{{Child: shipmentPackages, path: "expedicoes",
			keyed: &childCollection{detail: true, source: authoritativeObservation, identify: shipmentPackageRecord, observe: storeShipmentPackageLinks}}},
		ListOperation: ListShipments,
		doc:           &document{identify: shipmentRecord, badDetail: telemetry.NewCause("invalid shipment detail")},
	}
	t.Detail = DetailPolicy{Operation: GetShipment, PendingPredicate: detailPending,
		Dependencies: shipmentDependencies, Related: shipmentRelatedReads, StoreRelated: storeShipmentRelated}
	return []*Table{t, {
		Resource: shipmentPackages, Parent: shipments,
		typedFields: columns(
			dates("date:data"),
			text("status:situacao object_type:tipoObjeto"),
			// The contract gives no zone for this local Olist date-time.
			timestamps("issued_at:dataEmissao"),
			// Packaging has no readable Olist target, so its identity is data.
			integers("packaging_id:volume,embalagem,id"),
			one(packagingTypeCodes.integer("packaging_type", "volume,embalagem,tipo")),
			text("packaging_description:volume,embalagem,descricao"),
			numeric("width:volume,largura height:volume,altura length:volume,comprimento diameter:volume,diametro"+
				" gross_weight:volume,pesoBruto volume_count:volume,quantidadeVolumes"),
			text("tracking_code:logistica,codigoRastreio tracking_url:logistica,urlRastreio"),
			booleans("has_declared_value:logistica,possuiValorDeclarado"),
			numeric("declared_amount:logistica,valorDeclarado"),
			booleans("has_delivery_receipt:logistica,possuiAvisoRecebimento"),
		),
		// An order has a resource schema of its own: the package keeps its embedded
		// identity, and the related stage loads the order when Olist permits it.
		Relations: []ResourceRelation{
			rel("shipment_id", shipments),
			detailRef("order_id", Orders, "venda").placeholding(),
			detailRef("invoice_id", invoices, "notaFiscal"),
			detailRef("contact_id", Contacts, "destinatario"),
			detailRef("freight_method_id", freightMethods, "logistica,formaFrete"),
			detailRef("carrier_contact_id", Contacts, "logistica,transportador").asName(),
		},
	}}
}

func shipmentPackageReferences(item fields) ([]reference, error) {
	var refs []reference
	for _, relation := range shipmentPackages.table().Relations {
		if relation.detail == "" {
			continue
		}
		value, err := relation.value(item, true)
		if err != nil {
			return nil, err
		}
		refs = append(refs, reference{relation, value})
	}
	return refs, nil
}

func shipmentPackageRecord(body []byte) (fields, int64, error) {
	item, id, err := shipmentRecord(body)
	if err == nil {
		_, err = shipmentPackageReferences(item)
	}
	return item, id, err
}

func storeShipmentPackageLinks(ctx context.Context, tx Tx, account string, id, revision int64, item fields) error {
	return shipmentPackages.table().link(ctx, tx, record{account: account, row: id, revision: revision, item: item, detail: true})
}

// shipmentPackageItems returns the packages of a shipment detail.
func shipmentPackageItems(body []byte) (fields, []fields, error) {
	item, _, err := shipmentRecord(body)
	if err != nil {
		return nil, nil, err
	}
	rows, err := item.collection("expedicoes")
	if err != nil {
		return nil, nil, err
	}
	packages := make([]fields, 0, len(rows.Rows()))
	for _, body := range rows.Rows() {
		entry, _, err := shipmentPackageRecord(body)
		if err != nil {
			return nil, nil, err
		}
		packages = append(packages, entry)
	}
	return item, packages, nil
}

func shipmentDependencies(body []byte) ([]Dependency, error) {
	item, packages, err := shipmentPackageItems(body)
	if err != nil {
		return nil, err
	}
	var deps dependencySet
	if _, err := olistReference(item["formaEnvio"]); err != nil {
		return nil, err
	}
	deps.add(shippingMethods.Name, item["formaEnvio"])
	for _, entry := range packages {
		refs, err := shipmentPackageReferences(entry)
		if err != nil {
			return nil, err
		}
		for _, ref := range refs {
			// Orders use the related stage: their table is not a reference table.
			if ref.Target != Orders {
				deps.add(ref.Target.Name, ref.value.Body())
			}
		}
	}
	return deps.list, nil
}

func shipmentRelatedReads(_ int64, body []byte) ([]RelatedRead, error) {
	_, packages, err := shipmentPackageItems(body)
	if err != nil {
		return nil, err
	}
	var orders dependencySet
	for _, entry := range packages {
		if _, err := olistReference(entry["venda"]); err != nil {
			return nil, err
		}
		orders.add(Orders.Name, entry["venda"])
	}
	var reads []RelatedRead
	for _, order := range orders.list {
		reads = append(reads, RelatedRead{Resource: Orders.Name, Operation: GetOrder, PathIDs: map[string]int64{"idPedido": order.ID}})
	}
	return reads, nil
}

func storeShipmentRelated(ctx context.Context, tx Tx, account string, _, _ int64, read RelatedRead, revision int64, body []byte) error {
	if read.Operation != GetOrder {
		return telemetry.NewCause("unknown shipment related operation")
	}
	return Orders.table().Detail.Store(ctx, tx, account, read.PathIDs["idPedido"], revision, body)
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

func pickingTables() []*Table {
	status := pickingStatusCodes.integer("status", "situacao", pickingDetailStatusScope)
	status.listEnum = pickingListStatusScope
	listOnly := columns(dates("issue_date:dataEmissao"), integers("linked_source_id:idOrigemVinc"), text("linked_source_object:objOrigemVinc"))
	for i := range listOnly {
		listOnly[i].listOnly = true
	}
	return []*Table{
		{
			Resource: PickingOrders,
			typedFields: columns(
				one(status),
				detailOnly(one(pickingCheckoutCodes.integer("checkout_status", "situacaoCheckout")),
					text("freight_method:formaFrete source_object:objOrigem"), integers("source_status:situacaoOrigem"), text("volumes")),
				timestamps("created_at:dataCriacao separated_at:dataSeparacao checkout_at:dataCheckout"),
				listOnly,
				text("sales_channel_order_number:ecommerce,numeroPedidoCanalVenda"),
			),
			Relations: []ResourceRelation{
				ref("contact_id", Contacts, "cliente"), ref("order_id", Orders, "venda"), ref("invoice_id", invoices, "notaFiscal"),
				ref("shipping_method_id", shippingMethods, "formaEnvio"), ref("ecommerce_channel_id", ecommerce, "ecommerce"),
				detailRef("user_id", users, "idUsuarioEmbalador"),
			},
			// A detail without the items keeps the stored rows.
			Collections:   []Collection{{Child: pickingOrderItems, path: "itens"}},
			ListOperation: ListPickingOrders,
			Detail:        DetailPolicy{Operation: GetPickingOrder, PendingPredicate: detailPending, PendingDate: createdAt},
			doc: &document{identify: identifier(telemetry.NewCause("invalid picking order identity")),
				badDetail: telemetry.NewCause("invalid picking order detail")},
		},
		// The parent relation comes first: ParentColumn names it (D0073).
		{Resource: pickingOrderItems, Key: KeyPosition, Parent: PickingOrders, invalid: telemetry.NewCause("invalid picking order item"),
			typedFields: columns(numeric("quantity:quantidade"), text("unit:unidade location:localizacao additional_description:infoAdicional")),
			Relations:   relations(rel("picking_order_id", PickingOrders), catalogueRefs("produto"))},
	}
}
