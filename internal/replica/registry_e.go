package replica

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// The child routes of a product. The product detail carries five of them; the
// cost history and the change logs are child collections of the detail stage.
// A variant uses the same direct cost route as any other product.
const (
	GetProductAttachments   = "ObterAnexosProdutoAction"
	ListProductCosts        = "ListaCustosProdutoAction"
	GetProductManufacturing = "ObterProdutoFabricadoAction"
	GetProductKit           = "ObterProdutoKitAction"
	ListProductChangeLogs   = "ListarLogsAlteracaoProdutoAction"
	GetProductTags          = "ObterTagsProdutoAction"
	ListProductVariantCosts = "ListarProdutoVariacaoCustosAction"
)

var (
	productCosts               = Resource{Name: "product_costs", Label: "Product costs"}
	productTags                = Resource{Name: "product_tags"}
	productKitItems            = Resource{Name: "product_kit_items"}
	productManufacturing       = Resource{Name: "product_manufacturing_items"}
	productSuppliers           = Resource{Name: "product_suppliers"}
	productManufacturingStages = Resource{Name: "product_manufacturing_stages"}
	productAttachments         = Resource{Name: "product_attachments"}
	productChangeLogs          = Resource{Name: "product_change_logs", Label: "Product change logs"}

	// productQuantity is the numeric quantity of a kit line and of a production
	// line. The row writers below use the same field as the read model, so the
	// live decimal comma reaches both (0109 rule 3).
	productQuantity = typedField{column: "quantity", cast: "numeric", detailPath: "quantidade"}
)

// ProductCostFields are the money columns of the cost history of a product and
// of one of its variants: ListagemProdutoCustosResponseModel of both routes.
var productCostFields = []typedField{
	{column: "date", cast: "date", detailPath: "data"},
	{column: "current_balance", cast: "numeric", detailPath: "saldoAtual", money: true},
	{column: "previous_balance", cast: "numeric", detailPath: "saldoAnterior", money: true},
	{column: "cost_price_amount", cast: "numeric", detailPath: "precoCusto", money: true},
	{column: "average_cost_amount", cast: "numeric", detailPath: "custoMedio", money: true},
	{column: "sales_price_amount", cast: "numeric", detailPath: "precoVenda", money: true},
	{column: "recoverable_tax_amount", cast: "numeric", detailPath: "impostosRecuperaveis", money: true},
}

func parityGroupE() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: productCosts, Parent: Products, typedFields: productCostFields,
			ChildOperations: []string{ListProductVariantCosts},
			Relations:       []ResourceRelation{{"product_id", Products}},
			Detail:          DetailPolicy{Operation: ListProductCosts, StoreChild: productCosts.storeProductChild},
		},
		{
			Resource: productTags, Parent: Products,
			Relations:       []ResourceRelation{{"product_id", Products}, {"tag_id", Tags}},
			ChildOperations: []string{GetProductTags},
		},
		{
			Resource: productKitItems, Parent: Products,
			typedFields: []typedField{productQuantity},
			// The parent relation comes first: ParentColumn names it (D0073).
			Relations:       []ResourceRelation{{"parent_product_id", Products}, {"product_id", Products}, {"service_id", Services}},
			ChildOperations: []string{GetProductKit},
		},
		{
			Resource: productManufacturing, Parent: Products,
			typedFields: []typedField{productQuantity},
			// The parent relation comes first: ParentColumn names it (D0073).
			Relations:       []ResourceRelation{{"parent_product_id", Products}, {"product_id", Products}, {"service_id", Services}},
			ChildOperations: []string{GetProductManufacturing},
		},
		{Resource: productSuppliers, Parent: Products,
			Relations:   []ResourceRelation{{"product_id", Products}, {"supplier_contact_id", Contacts}},
			typedFields: []typedField{{column: "supplier_product_code", detailPath: "codigoProdutoNoFornecedor"}}},
		{Resource: productManufacturingStages, Parent: Products,
			Relations:   []ResourceRelation{{"product_id", Products}},
			typedFields: []typedField{{column: "description"}}},
		{
			Resource: productAttachments, Parent: Products, typedFields: []typedField{
				{column: "url", detailPath: "url"},
				{column: "external", cast: "boolean", detailPath: "externo"},
			},
			Relations:       []ResourceRelation{{"product_id", Products}},
			ChildOperations: []string{GetProductAttachments},
		},
		{
			Resource: productChangeLogs, Parent: Products, typedFields: []typedField{
				{column: "user_name", detailPath: "nomeUsuario"},
				{column: "action", detailPath: "acao"},
				{column: "origin", detailPath: "origem"},
				{column: "origin_description", detailPath: "descricaoOrigem"},
				{column: "occurred_at", cast: "timestamptz", detailPath: "dataHora"},
			},
			Relations: []ResourceRelation{{"product_id", Products}},
			Detail:    DetailPolicy{Operation: ListProductChangeLogs, StoreChild: productChangeLogs.storeProductChild},
		},
	}
}

// identifyChild returns the fields and the Olist identity of one child record.
func identifyChild(body []byte) (fields, int64, error) {
	var item fields
	if json.Unmarshal(body, &item) != nil || item.id("id") <= 0 {
		return nil, 0, errors.New("invalid child identity")
	}
	return item, item.id("id"), nil
}

// storeProductDetail writes the product detail and the children it carries. The
// detail is the whole set of each, so a child that it omits is deleted at once.
func storeProductDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	normalized, err := storeParentObservation(ctx, tx, account, Products.Name, revision, body)
	if err != nil {
		return err
	}
	var product fields
	if json.Unmarshal(normalized, &product) != nil || product == nil {
		return errors.New("invalid product detail")
	}
	productSpec, _ := ResourceByName(Products.Name)
	// An observation that another detail replaced keeps the children it wrote.
	var productID int64
	err = tx.QueryRow(ctx, `SELECT id FROM replica.products
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND detail=$4`, account, id, revision, normalized).Scan(&productID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := storeProductVariants(ctx, tx, account, id, productID, revision, product); err != nil {
		return err
	}
	attachments, err := product.collection("anexos")
	if err != nil {
		return err
	}
	if attachments.Present() {
		// Olist can repeat an attachment unchanged in one detail. The detail
		// keeps both entries; the child table stores the attachment once.
		_, rows, err := uniqueReferences(attachments.Rows())
		if err != nil {
			return err
		}
		if err := productAttachments.storeChildPage(ctx, tx, account, id, revision, revision, ListPage{Items: rows}, true,
			childCollection{detail: true, source: authoritativeObservation, identify: identifyChild}); err != nil {
			return err
		}
	}
	for _, linked := range []struct {
		resource Resource
		path     string
		write    childLinkWriter
	}{
		{productTags, "tags", storeProductTagRow},
		{productKitItems, "kit", storeProductKitRow},
	} {
		rows, err := product.collection(linked.path)
		if err != nil {
			return err
		}
		if !rows.Present() {
			continue
		}
		_, ok := productSpec.Collection(linked.resource)
		if !ok {
			return errors.New("undeclared product collection")
		}
		childRows := rows.Rows()
		if linked.resource == productTags {
			_, childRows, err = uniqueReferences(childRows)
			if err != nil {
				return err
			}
		}
		if err := linked.resource.replaceChildLinks(ctx, tx, account, id, revision, revision, childRows, authoritativeObservation,
			linked.write); err != nil {
			return err
		}
	}
	if rows, observed, err := ownedRows(product["fornecedores"], false); err != nil {
		return err
	} else if observed {
		if err := productSuppliers.replaceOrdinalRows(ctx, tx, account, id, revision, revision, rows, authoritativeObservation, storeProductSupplierRow); err != nil {
			return err
		}
	}
	production := product.nested("producao")
	if production == nil {
		return nil
	}
	stages, observed, err := ownedRows(production["etapas"], false)
	if err != nil {
		return err
	}
	if observed {
		for _, body := range stages {
			var description *string
			if json.Unmarshal(body, &description) != nil || description == nil {
				return telemetry.NewCause("invalid manufacturing stage")
			}
		}
		if err := productManufacturingStages.replaceOrdinalRows(ctx, tx, account, id, revision, revision, stages,
			authoritativeObservation, snapshotValueRow(productManufacturingStages)); err != nil {
			return err
		}
	}
	components, err := production.collection("produtos")
	if err != nil || !components.Present() {
		return err
	}
	return productManufacturing.replaceChildLinks(ctx, tx, account, id, revision, revision, components.Rows(),
		authoritativeObservation, storeProductManufacturingRow)
}

func storeProductSupplierRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) (bool, error) {
	item, err := decodeObject(body, telemetry.NewCause("invalid product supplier"))
	if err != nil {
		return false, err
	}
	ref, err := olistReference(item["id"])
	if err != nil {
		return false, err
	}
	var contact *int64
	if ref.ID() > 0 {
		// The product-specific code belongs to this line, not to the contact.
		identity, err := json.Marshal(fields{"id": item["id"], "nome": item["nome"]})
		if err != nil {
			return false, err
		}
		ref, err := olistReference(identity)
		if err != nil {
			return false, err
		}
		contact, err = storeReference(ctx, tx, account, Contacts.Name, revision, ref, false, true)
		if err != nil {
			return false, err
		}
	}
	typed := projectInsert(productSuppliers.spec().typedFields)
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_suppliers AS s
 (account_id,product_id,ordinal,raw,revision,supplier_contact_id`+typed.columns+`)
 SELECT $1,$2,$3,r,$5,$6`+typed.values+` FROM (SELECT $4::jsonb r) item
 ON CONFLICT (account_id,product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,supplier_contact_id=excluded.supplier_contact_id`+
		snapshotAssignments(productSuppliers.spec().typedFields, "s")+`
 WHERE replica.observation_is_current(s.revision,excluded.revision,NULL,NULL)`, account, productID, ordinal, body, revision, contact)
	return true, err
}

// childLinkWriter upserts one row of a child collection without an Olist
// identity, keyed by (account_id, parent, ordinal). It reports whether it wrote
// the row of that position.
type childLinkWriter func(context.Context, Tx, string, int64, int64, int64, []byte) (bool, error)

// storeProductChild replaces one child collection of a product from its own
// route. The child route answers one complete collection of the parent.
func (r Resource) storeProductChild(ctx context.Context, tx Tx, account string, productOlistID, parentRevision, revision int64, body []byte) error {
	spec, ok := ResourceByName(r.Name)
	if !ok || spec.Parent != Products {
		return errors.New("product child has no registered parent")
	}
	page, err := decodeResourceList(r.Name, body, 0, referenceListID)
	if err != nil {
		return err
	}
	return r.storeChildPage(ctx, tx, account, productOlistID, parentRevision, revision, page, true,
		childCollection{identify: identifyChild, parentKey: r == productCosts})
}

// Products own their identity and lifetime. The parent detail can supply a
// parent link or grid that a variant's own response does not carry.
func storeProductVariants(ctx context.Context, tx Tx, account string, upstreamID, productID, revision int64, product fields) error {
	variants, err := product.collection("variacoes")
	if err != nil || !variants.Present() {
		return err
	}
	refs, _, err := uniqueReferences(variants.Rows())
	if err != nil {
		return err
	}
	ids := make([]int64, 0, len(refs))
	for _, variant := range refs {
		if variant.ID() == upstreamID {
			continue
		}
		local, err := StoreReference(ctx, tx, account, Products.Name, revision, variant, false)
		if err != nil {
			return err
		}
		if local == nil {
			continue
		}
		ids = append(ids, *local)
		if _, err := tx.Exec(ctx, `UPDATE replica.products SET
 parent_product_id=CASE WHEN COALESCE(detail ? 'produtoPai',false) THEN parent_product_id ELSE $3 END,
 variant_grid=CASE WHEN COALESCE(detail ? 'grade',false) THEN variant_grid ELSE COALESCE(NULLIF($5::jsonb->'grade','null'),variant_grid) END,
 variant_revision=$4
 WHERE account_id=$1 AND id=$2 AND deleted_at IS NULL AND COALESCE(variant_revision,0)<=$4`,
			account, *local, productID, revision, variant.Body()); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE replica.products SET parent_product_id=NULL,variant_revision=$4
 WHERE account_id=$1 AND parent_product_id=$2 AND id <> ALL($3) AND COALESCE(variant_revision,0)<=$4
 AND NOT COALESCE(detail ? 'produtoPai',false)`, account, productID, ids, revision)
	return err
}

// A reordered tag leaves its previous position before the new row claims it.
func storeProductTagRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) (bool, error) {
	tag, err := StoreRecord(ctx, tx, account, Tags.Name, revision, body, false)
	if err != nil {
		return false, err
	}
	if tag == nil {
		return false, errors.New("invalid product tag")
	}
	if _, err := tx.Exec(ctx, `UPDATE replica.product_tags SET deleted_at=statement_timestamp(),revision=$5
 WHERE account_id=$1 AND product_id=$2 AND tag_id=$3 AND ordinal<>$4 AND deleted_at IS NULL AND revision<$5`,
		account, productID, *tag, ordinal, revision); err != nil {
		return false, err
	}
	// A preceding position can vacate this row in the same observation.
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_tags AS t (account_id,product_id,ordinal,raw,revision,tag_id)
 VALUES ($1,$2,$3,$4,$5,$6)
 ON CONFLICT (account_id,product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,tag_id=excluded.tag_id
 WHERE replica.observation_is_current(t.revision,excluded.revision,NULL,NULL)
 OR t.revision=excluded.revision AND t.deleted_at IS NOT NULL`, account, productID, ordinal, body, revision, *tag)
	return true, err
}

func storeProductKitRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) (bool, error) {
	component, present, err := childProduct(ctx, tx, account, revision, body)
	if err != nil {
		return false, err
	}
	if present && component.empty() {
		// A present 0 or null names no component, and the column rejects NULL:
		// the position writes no row, so the row that held it retires.
		return false, nil
	}
	quantity := projectInsert([]typedField{productQuantity})
	// An omitted component is no observation of the key: the row of this position
	// keeps its component, stores the other fields and resets its miss count. A row
	// that does not exist yet is not created from an omitted reference.
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_kit_items AS k
 (account_id,parent_product_id,ordinal,raw,revision,synced_at,missed_scans,product_id,service_id`+quantity.columns+`)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,
  CASE WHEN $7 THEN $6::bigint ELSE (SELECT product_id FROM replica.product_kit_items k0
   WHERE k0.account_id=$1 AND k0.parent_product_id=$2 AND k0.ordinal=$3 AND k0.deleted_at IS NULL) END,
  CASE WHEN $7 THEN $8::bigint ELSE (SELECT service_id FROM replica.product_kit_items k0
   WHERE k0.account_id=$1 AND k0.parent_product_id=$2 AND k0.ordinal=$3 AND k0.deleted_at IS NULL) END`+quantity.values+`
 FROM (SELECT $4::jsonb r) s
 WHERE $7 OR EXISTS (SELECT FROM replica.product_kit_items k0
  WHERE k0.account_id=$1 AND k0.parent_product_id=$2 AND k0.ordinal=$3 AND k0.deleted_at IS NULL)
 ON CONFLICT (account_id,parent_product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 `+catalogueObserved("k", "$7")+`,
 quantity=excluded.quantity
 WHERE replica.observation_is_current(k.revision,excluded.revision,NULL,NULL)
 AND ($7 OR k.deleted_at IS NULL)`,
		account, productID, ordinal, body, revision, component.product, present, component.service)
	return true, err
}

func storeProductManufacturingRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) (bool, error) {
	component, present, err := childProduct(ctx, tx, account, revision, body)
	if err != nil {
		return false, err
	}
	quantity := projectInsert([]typedField{productQuantity})
	// An absent component keeps the stored product; a present 0 or null clears it.
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_manufacturing_items AS m
 (account_id,parent_product_id,ordinal,raw,revision,synced_at,missed_scans,product_id,service_id`+quantity.columns+`)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,CASE WHEN $7 THEN $6::bigint END,CASE WHEN $7 THEN $8::bigint END`+quantity.values+`
 FROM (SELECT $4::jsonb r) s
 ON CONFLICT (account_id,parent_product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 `+catalogueObserved("m", "$7")+`,
 quantity=excluded.quantity
 WHERE replica.observation_is_current(m.revision,excluded.revision,NULL,NULL)`,
		account, productID, ordinal, body, revision, component.product, present, component.service)
	return true, err
}

// childProduct reads the component that a kit line or a production line names,
// and reports whether the line carried the reference at all. An absent
// reference is no observation; a present one that names no record (0 or null)
// is an explicit unset reference (0109 rule 2).
func childProduct(ctx context.Context, tx Tx, account string, revision int64, body []byte) (catalogueLink, bool, error) {
	var link catalogueLink
	row, err := decodeObject(body, telemetry.NewCause("invalid product child"))
	if err != nil {
		return link, false, err
	}
	productRef, err := olistReference(row["produto"])
	if err != nil {
		return link, false, err
	}
	if !productRef.Present() {
		return link, false, nil
	}
	if productRef.Body() == nil {
		return link, true, nil
	}
	link, err = storeCatalogueReference(ctx, tx, account, revision, productRef, itemType(productRef.Body()))
	return link, true, err
}
