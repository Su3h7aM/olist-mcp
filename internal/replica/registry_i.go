package replica

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	ListShipments           = "ListarAgrupamentosAction"
	GetShipment             = "ObterAgrupamentoAction"
	shipmentSaleStatusScope = schemaProperties + "ExpedicaoVendaResponseModel/properties/situacao"
	invoiceStatusScope      = schemaProperties + "ExpedicaoNotaResponseModel/properties/situacao"
	packagingTypeScope      = schemaProperties + "EmbalagemResponseModel/properties/tipo"
)

var (
	shipments        = Resource{Name: "shipments", Label: "Shipments", Interval: 15 * time.Minute}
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
	{column: "object_id", cast: "bigint", detailPath: "idObjeto"},
	// The contract gives no zone for this local Olist date-time.
	{column: "issue_date", detailPath: "dataEmissao", transform: invoiceTimestamp},
	{column: "sale_number", cast: "bigint", detailPath: "venda,numero"},
	{column: "sale_date", cast: "date", detailPath: "venda,data"},
	codeSlug(orderStatusCodes, typedField{column: "sale_status", detailPath: "venda,situacao", enum: shipmentSaleStatusScope}),
	{column: "invoice_number", cast: "bigint", detailPath: "notaFiscal,numero"},
	{column: "invoice_date", cast: "date", detailPath: "notaFiscal,data"},
	codeSlug(invoiceStatusCodes, typedField{column: "invoice_status", detailPath: "notaFiscal,situacao", enum: invoiceStatusScope}),
	// Packaging has no readable Olist target, so its identity is data.
	{column: "packaging_id", cast: "bigint", detailPath: "volume,embalagem,id"},
	enumSlug(typedField{column: "packaging_type", detailPath: "volume,embalagem,tipo", enum: packagingTypeScope}),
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
	{column: "declared_value", cast: "numeric", detailPath: "logistica,valorDeclarado", money: true},
	{column: "has_delivery_receipt", cast: "boolean", detailPath: "logistica,possuiAvisoRecebimento"},
}

func parityGroupI() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: shipments, typedFields: shipmentFields,
			ListOperation: ListShipments, DecodePage: decodeShipmentPage, StorePage: storeShipmentPage,
			Detail: DetailPolicy{
				Operation: GetShipment, PendingPredicate: detailPending,
				OrderBy: "date DESC NULLS LAST,olist_id DESC", Dependencies: shipmentDependencies,
				Store: storeShipmentDetail, Related: shipmentRelatedReads, StoreRelated: storeShipmentRelated,
				Refresh: standardDetailRefresh,
			},
			Relations: []ResourceRelation{{"shipping_method_id", shippingMethods}},
		},
		{
			Resource: shipmentPackages, Parent: shipments, typedFields: shipmentPackageFields,
			Relations: []ResourceRelation{
				{"shipment_id", shipments}, {"order_id", Orders}, {"invoice_id", invoices},
				{"contact_id", Contacts}, {"freight_method_id", freightMethods}, {"carrier_id", carriers},
			},
		},
	}
}

// shipmentRecord keeps undocumented keys in raw. Only the identity is required:
// references decode where the store reads them, so a list summary without an
// identity stays readable (decoded.Optional, 0109).
func shipmentRecord(body []byte) (fields, int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 {
		return nil, 0, telemetry.NewCause("invalid shipment identity")
	}
	return item, item.id("id"), nil
}

func decodeShipmentPage(body []byte, limit, offset int64) (ListPage, error) {
	var envelope fields
	if json.Unmarshal(body, &envelope) == nil && envelope != nil && envelope["itens"] != nil && envelope["paginacao"] != nil {
		// Keep the shared pagination and count checks, but do not reject an
		// upstream envelope key that the contract does not document.
		if normalized, err := json.Marshal(fields{"itens": envelope["itens"], "paginacao": envelope["paginacao"]}); err == nil {
			body = normalized
		}
	}
	return decodeResourcePage(body, limit, offset, func(item []byte) (int64, error) {
		_, id, err := shipmentRecord(item)
		return id, err
	})
}

func storeShipmentPage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	typed := shipments.typedProjection(false, "s", "list_item")
	for i, body := range page.Items {
		item, id, err := shipmentRecord(body)
		if err != nil {
			return err
		}
		if scan == 0 {
			if err := shipments.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		// A list summary can carry a partial record without an identity, which
		// names no row and keeps the stored key (decoded.Optional).
		shippingMethod, err := olistReferenceOptional(item["formaEnvio"])
		if err != nil {
			return err
		}
		methodKey, err := StoreReference(ctx, tx, account, shippingMethods.Name, revision, shippingMethod, false)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO `+shipments.Table()+` AS s
 (account_id,olist_id,list_item,raw,list_revision,revision,detail_pending,shipping_method_id`+typed.columns+`)
 SELECT $1,$2,$3,$3,$4,$4,true,$5`+typed.values+` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,
  `+referenceAssignment("s", "shipping_method_id", "list_item", "formaEnvio")+`,
  detail_pending=s.detail_pending OR (s.revision<excluded.revision AND (s.deleted_at IS NOT NULL OR s.list_item IS DISTINCT FROM excluded.list_item)),
  raw=CASE WHEN s.detail IS NULL OR s.deleted_at IS NOT NULL THEN excluded.raw ELSE s.raw END,
  revision=GREATEST(s.revision,excluded.revision),synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0`+typed.assignments+`
 WHERE (s.deleted_at IS NULL OR s.revision<excluded.revision)
  AND replica.observation_is_current(COALESCE(s.list_revision,0),excluded.list_revision,NULL,NULL)`, account, id, body, revision, methodKey)
		if err != nil {
			return err
		}
		if scan != 0 {
			if err := shipments.setPosition(ctx, tx, account, id, scan, page.Page.Offset+int64(i), page.PartitionStart, body, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func storeShipmentDetail(ctx context.Context, tx Tx, account string, upstreamID, revision int64, body []byte) error {
	item, id, err := shipmentRecord(body)
	if err != nil || id != upstreamID {
		return telemetry.NewCause("invalid shipment detail")
	}
	packages, err := item.collection("expedicoes")
	if err != nil {
		return err
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	shippingMethod, err := olistReference(item["formaEnvio"])
	if err != nil {
		return err
	}
	methodKey, err := StoreReference(ctx, tx, account, shippingMethods.Name, revision, shippingMethod, false)
	if err != nil {
		return err
	}
	typed := shipments.typedProjection(true, "s", "detail")
	var localID int64
	err = tx.QueryRow(ctx, `INSERT INTO `+shipments.Table()+` AS s
 (account_id,olist_id,detail,raw,revision,shipping_method_id,detail_checked_at`+typed.columns+`)
 SELECT $1,$2,$3,$3,$4,$5,statement_timestamp()`+typed.values+` FROM (SELECT $3::jsonb r) item
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  detail=excluded.detail,raw=excluded.raw,revision=excluded.revision,synced_at=excluded.synced_at,
  deleted_at=NULL,missed_scans=0,detail_pending=false,detail_checked_at=excluded.detail_checked_at,
  `+referenceAssignment("s", "shipping_method_id", "detail", "formaEnvio")+typed.assignments+`
 WHERE replica.observation_is_current(s.revision,excluded.revision,NULL,NULL)
 RETURNING id`, account, id, body, revision, methodKey).Scan(&localID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !packages.Present() {
		// The detail does not carry the packages: the stored rows stay.
		return nil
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
		{"carrier_id", carriers.Name, logistics["transportador"]},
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
		{ResourceRelation{"carrier_id", carriers}, "transportador", false},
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
	err := tx.QueryRow(ctx, `INSERT INTO `+resource.Table()+` AS o (account_id,olist_id,raw,revision,detail_pending)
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
