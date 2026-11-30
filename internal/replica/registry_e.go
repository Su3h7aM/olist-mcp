package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// The child routes of a product. The product detail carries five of them; the
// cost history and the change logs are child collections of the detail stage,
// and the variant costs follow one related read per variant.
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
	productVariants      = Resource{Name: "product_variants"}
	productVariantCosts  = Resource{Name: "product_variant_costs"}
	productCosts         = Resource{Name: "product_costs"}
	productTags          = Resource{Name: "product_tags"}
	productKitItems      = Resource{Name: "product_kit_items"}
	productManufacturing = Resource{Name: "product_manufacturing"}
	productAttachments   = Resource{Name: "product_attachments"}
	productChangeLogs    = Resource{Name: "product_change_logs"}

	// productQuantity is the numeric quantity of a kit line and of a production
	// line. The row writers below use the same field as the read model, so the
	// live decimal comma reaches both (0109 rule 3).
	productQuantity = typedField{column: "quantity", cast: "numeric", detailPath: "quantidade"}
)

// ProductCostFields are the money columns of the cost history of a product and
// of one of its variants: ListagemProdutoCustosResponseModel of both routes.
var productCostFields = []typedField{
	{column: "date", cast: "date", detailPath: "data"},
	{column: "current_balance", cast: "numeric", detailPath: "saldoAtual"},
	{column: "previous_balance", cast: "numeric", detailPath: "saldoAnterior"},
	{column: "cost_price", cast: "numeric", detailPath: "precoCusto"},
	{column: "average_cost", cast: "numeric", detailPath: "custoMedio"},
	{column: "sales_price", cast: "numeric", detailPath: "precoVenda"},
	{column: "recoverable_taxes", cast: "numeric", detailPath: "impostosRecuperaveis"},
}

func parityGroupE() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: productVariants, Parent: Products, typedFields: []typedField{
				{column: "name", detailPath: "descricao"},
				{column: "sku", detailPath: "sku"},
				{column: "gtin", detailPath: "gtin"},
				{column: "price", cast: "numeric", detailPath: "precos,preco"},
				{column: "promotional_price", cast: "numeric", detailPath: "precos,precoPromocional"},
				{column: "cost_price", cast: "numeric", detailPath: "precos,precoCusto"},
				{column: "average_cost_price", cast: "numeric", detailPath: "precos,precoCustoMedio"},
				{column: "control", cast: "boolean", detailPath: "estoque,controlar"},
				{column: "made_to_order", cast: "boolean", detailPath: "estoque,sobEncomenda"},
				{column: "preparation_days", cast: "bigint", detailPath: "estoque,diasPreparacao"},
				{column: "location", detailPath: "estoque,localizacao"},
				{column: "minimum", cast: "numeric", detailPath: "estoque,minimo"},
				{column: "maximum", cast: "numeric", detailPath: "estoque,maximo"},
				{column: "quantity", cast: "numeric", detailPath: "estoque,quantidade"},
				{column: "grid", cast: "jsonb", detailPath: "grade"},
			},
			Relations: []ResourceRelation{{"product_id", Products}},
		},
		{
			Resource: productVariantCosts, Parent: productVariants, typedFields: productCostFields,
			Relations:       []ResourceRelation{{"product_variant_id", productVariants}},
			ChildOperations: []string{ListProductVariantCosts},
		},
		{
			Resource: productCosts, Parent: Products, typedFields: productCostFields,
			Relations: []ResourceRelation{{"product_id", Products}},
			Detail:    DetailPolicy{Operation: ListProductCosts, StoreChild: productCosts.storeProductChild},
		},
		{
			Resource: productTags, Parent: Products, typedFields: []typedField{
				{column: "name", detailPath: "nome"},
				{column: "tag_group_name", detailPath: "nomeGrupoTag"},
			},
			Relations:       []ResourceRelation{{"product_id", Products}, {"tag_id", Tags}, {"tag_group_id", TagGroups}},
			ChildOperations: []string{GetProductTags},
		},
		{
			Resource: productKitItems, Parent: Products,
			typedFields: []typedField{productQuantity},
			// The parent relation comes first: ParentColumn names it (D0073).
			Relations:       []ResourceRelation{{"parent_product_id", Products}, {"product_id", Products}},
			ChildOperations: []string{GetProductKit},
		},
		{
			Resource: productManufacturing, Parent: Products,
			// stages copies producao.etapas and is not a path of the line.
			typedFields: []typedField{productQuantity},
			// The parent relation comes first: ParentColumn names it (D0073).
			Relations:       []ResourceRelation{{"parent_product_id", Products}, {"product_id", Products}},
			ChildOperations: []string{GetProductManufacturing},
		},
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
				{column: "date_time", cast: "timestamptz", detailPath: "dataHora"},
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
// product detail is one complete collection of each, so the shared child store
// applies the two-collection tombstone of the parity work.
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
	for _, embedded := range []struct {
		resource Resource
		path     string
	}{
		{productVariants, "variacoes"},
		{productAttachments, "anexos"},
	} {
		rows, err := product.collection(embedded.path)
		if err != nil {
			return err
		}
		if !rows.Present() {
			continue
		}
		collection, ok := productSpec.Collection(embedded.resource)
		if !ok {
			return errors.New("undeclared product collection")
		}
		if err := embedded.resource.storeChildPage(ctx, tx, account, id, revision, revision, ListPage{Items: rows.Rows()}, true,
			childCollection{detail: true, identify: identifyChild}); err != nil {
			return err
		}
		if err := markCollectionObserved(ctx, tx, Products, account, id, collection, revision); err != nil {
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
		collection, ok := productSpec.Collection(linked.resource)
		if !ok {
			return errors.New("undeclared product collection")
		}
		if err := linked.resource.replaceCollection(ctx, tx, account, id, revision, revision, collection, rows.Rows(), linked.write); err != nil {
			return err
		}
	}
	production := product.nested("producao")
	if production == nil {
		return nil
	}
	rows, err := production.collection("produtos")
	if err != nil {
		return err
	}
	// The steps are their own observation: write them only when the process
	// carries them, and keep the stored ones when it does not.
	var stages json.RawMessage
	stagesObserved := false
	if raw := production["etapas"]; len(raw) != 0 && string(bytes.TrimSpace(raw)) != "null" {
		stages, stagesObserved = raw, true
	}
	if !rows.Present() {
		// A null or absent component collection is no observation of it: the
		// stored lines stay.
		if !stagesObserved {
			return nil
		}
		tag, err := tx.Exec(ctx, `UPDATE `+productManufacturing.Table()+` m SET stages=$3
 FROM replica.products p
 WHERE m.account_id=$1 AND m.parent_product_id=p.id AND p.account_id=$1 AND p.olist_id=$2
 AND m.deleted_at IS NULL`, account, id, stages)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			// A process with steps and no component keeps one row for its steps,
			// and no component collection is reconciled.
			var localID int64
			if err := tx.QueryRow(ctx, `SELECT id FROM replica.products
 WHERE account_id=$1 AND olist_id=$2 AND deleted_at IS NULL`, account, id).Scan(&localID); err != nil {
				return err
			}
			_, err = storeProductManufacturingRow(ctx, tx, account, localID, 0, revision, []byte(`{}`), stages, true)
			return err
		}
		return nil
	}
	manufacturing := func(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) (bool, error) {
		return storeProductManufacturingRow(ctx, tx, account, productID, ordinal, revision, body, stages, stagesObserved)
	}
	collection, ok := productSpec.Collection(productManufacturing)
	if !ok {
		return errors.New("undeclared product collection")
	}
	return productManufacturing.replaceCollection(ctx, tx, account, id, revision, revision, collection, rows.Rows(), manufacturing)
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
		childCollection{identify: identifyChild})
}

// productRelatedReads lists the routes that the product detail does not carry
// and whose path needs both the product and one of its variants.
func productRelatedReads(id int64, body []byte) ([]RelatedRead, error) {
	var product fields
	if json.Unmarshal(body, &product) != nil || product == nil {
		return nil, errors.New("invalid product detail")
	}
	variants, err := product.collection("variacoes")
	if err != nil {
		return nil, err
	}
	reads := make([]RelatedRead, 0, len(variants.Rows()))
	for _, variant := range variants.Rows() {
		var row fields
		if json.Unmarshal(variant, &row) != nil || row.id("id") <= 0 {
			return nil, errors.New("invalid product variant")
		}
		reads = append(reads, RelatedRead{Operation: ListProductVariantCosts,
			PathIDs: map[string]int64{"idProduto": id, "idVariacao": row.id("id")}})
	}
	return reads, nil
}

func storeProductRelated(ctx context.Context, tx Tx, account string, id, parentRevision int64, read RelatedRead, revision int64, body []byte) error {
	if read.Operation != ListProductVariantCosts {
		return errors.New("unknown product related operation " + read.Operation)
	}
	page, err := decodeResourceList(productVariantCosts.Name, body, 0, referenceListID)
	if err != nil {
		return err
	}
	return productVariantCosts.storeChildPage(ctx, tx, account, read.PathIDs["idVariacao"], parentRevision, revision,
		page, true, childCollection{identify: identifyChild})
}

func storeProductTagRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) (bool, error) {
	tag, err := storeRecord(ctx, tx, account, Tags.Name, revision, body, false)
	if err != nil {
		return false, err
	}
	if tag == nil {
		return false, errors.New("invalid product tag")
	}
	item, err := decodeObject(body, telemetry.NewCause("invalid product tag"))
	if err != nil {
		return false, err
	}
	groupRef, err := olistReference(item["idGrupoTag"])
	if err != nil {
		return false, err
	}
	group, err := StoreReference(ctx, tx, account, TagGroups.Name, revision, groupRef, false)
	if err != nil {
		return false, err
	}
	// An absent tag group keeps the stored one; a present 0 or null clears it.
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_tags AS t
 (account_id,product_id,ordinal,raw,revision,synced_at,missed_scans,tag_id,tag_group_id,name,tag_group_name)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,$6,$7,r#>>'{nome}',r#>>'{nomeGrupoTag}'
 FROM (SELECT $4::jsonb r) s
 ON CONFLICT (account_id,product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,tag_id=excluded.tag_id,
 tag_group_id=CASE WHEN $8 THEN excluded.tag_group_id ELSE t.tag_group_id END,
 name=excluded.name,tag_group_name=excluded.tag_group_name
 WHERE replica.observation_is_current(t.revision,excluded.revision,NULL,NULL)`,
		account, productID, ordinal, body, revision, *tag, group, groupRef.Present())
	return true, err
}

func storeProductKitRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) (bool, error) {
	component, present, err := childProduct(ctx, tx, account, revision, body)
	if err != nil {
		return false, err
	}
	if present && component == nil {
		// A present 0 or null names no component, and the column rejects NULL:
		// the position writes no row and retires after two collections without it.
		return false, nil
	}
	quantity := projectInsert([]typedField{productQuantity})
	// An omitted component is no observation of the key: the row of this position
	// keeps its product, stores the other fields and resets its miss count. A row
	// that does not exist yet is not created from an omitted reference.
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_kit_items AS k
 (account_id,parent_product_id,ordinal,raw,revision,synced_at,missed_scans,product_id`+quantity.columns+`)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,
  CASE WHEN $7 THEN $6::bigint ELSE (SELECT product_id FROM replica.product_kit_items k0
   WHERE k0.account_id=$1 AND k0.parent_product_id=$2 AND k0.ordinal=$3 AND k0.deleted_at IS NULL) END`+quantity.values+`
 FROM (SELECT $4::jsonb r) s
 WHERE $7 OR EXISTS (SELECT FROM replica.product_kit_items k0
  WHERE k0.account_id=$1 AND k0.parent_product_id=$2 AND k0.ordinal=$3 AND k0.deleted_at IS NULL)
 ON CONFLICT (account_id,parent_product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 product_id=CASE WHEN $7 THEN excluded.product_id ELSE k.product_id END,
 quantity=excluded.quantity
 WHERE replica.observation_is_current(k.revision,excluded.revision,NULL,NULL)
 AND ($7 OR k.deleted_at IS NULL)`,
		account, productID, ordinal, body, revision, component, present)
	return true, err
}

// storeProductManufacturingRow keeps one line of a production process. The
// steps belong to the parent, so every line copies them.
func storeProductManufacturingRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte, stages json.RawMessage, stagesObserved bool) (bool, error) {
	component, present, err := childProduct(ctx, tx, account, revision, body)
	if err != nil {
		return false, err
	}
	quantity := projectInsert([]typedField{productQuantity})
	// An absent component keeps the stored product; a present 0 or null clears it.
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_manufacturing AS m
 (account_id,parent_product_id,ordinal,raw,revision,synced_at,missed_scans,product_id`+quantity.columns+`,stages)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,CASE WHEN $7 THEN $6::bigint END`+quantity.values+`,CASE WHEN $9 THEN $8::jsonb END
 FROM (SELECT $4::jsonb r) s
 ON CONFLICT (account_id,parent_product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,
 product_id=CASE WHEN $7 THEN excluded.product_id ELSE m.product_id END,
 quantity=excluded.quantity,
 stages=CASE WHEN $9 THEN excluded.stages ELSE m.stages END
 WHERE replica.observation_is_current(m.revision,excluded.revision,NULL,NULL)`,
		account, productID, ordinal, body, revision, component, present, stages, stagesObserved)
	return true, err
}

// childProduct reads the component product that a kit line or a production line
// names, and reports whether the line carried the reference at all. An absent
// reference is no observation; a present one that names no product (0 or null)
// is an explicit unset reference (0109 rule 2).
func childProduct(ctx context.Context, tx Tx, account string, revision int64, body []byte) (*int64, bool, error) {
	row, err := decodeObject(body, telemetry.NewCause("invalid product child"))
	if err != nil {
		return nil, false, err
	}
	productRef, err := olistReference(row["produto"])
	if err != nil {
		return nil, false, err
	}
	if !productRef.Present() {
		return nil, false, nil
	}
	if productRef.Body() == nil {
		return nil, true, nil
	}
	product, err := StoreReference(ctx, tx, account, Products.Name, revision, productRef, false)
	if err != nil {
		return nil, true, err
	}
	if product == nil {
		return nil, true, errors.New("invalid product child reference")
	}
	return product, true, nil
}
