package replica

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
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
			typedFields: []typedField{{column: "quantity", cast: "numeric", detailPath: "quantidade"}},
			// The parent relation comes first: ParentColumn names it (D0073).
			Relations:       []ResourceRelation{{"parent_product_id", Products}, {"product_id", Products}},
			ChildOperations: []string{GetProductKit},
		},
		{
			Resource: productManufacturing, Parent: Products,
			// stages copies producao.etapas and is not a path of the line.
			typedFields: []typedField{{column: "quantity", cast: "numeric", detailPath: "quantidade"}},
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
	if err := Products.StoreReferenceDetail(ctx, tx, account, id, revision, body); err != nil {
		return err
	}
	var product fields
	if json.Unmarshal(body, &product) != nil || product == nil {
		return errors.New("invalid product detail")
	}
	// An observation that another detail replaced keeps the children it wrote.
	var productID int64
	err := tx.QueryRow(ctx, `SELECT id FROM replica.products
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3 AND detail=$4`, account, id, revision, body).Scan(&productID)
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
		rows, err := childItems(product, embedded.path)
		if err != nil || rows == nil {
			if err != nil {
				return err
			}
			continue
		}
		if err := embedded.resource.storeChildPage(ctx, tx, account, id, revision, revision, ListPage{Items: rows}, true,
			childCollection{detail: true, identify: identifyChild}); err != nil {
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
		rows, err := childItems(product, linked.path)
		if err != nil || rows == nil {
			if err != nil {
				return err
			}
			continue
		}
		if err := linked.resource.replaceChildLinks(ctx, tx, account, id, revision, revision, rows, linked.write); err != nil {
			return err
		}
	}
	production := product.nested("producao")
	if production == nil {
		return nil
	}
	rows, err := childItems(production, "produtos")
	if err != nil {
		return err
	}
	var stages json.RawMessage
	if raw := production["etapas"]; raw != nil {
		stages = raw
	}
	if rows == nil {
		// A process with steps and no component keeps one row for its steps.
		rows = []json.RawMessage{json.RawMessage(`{}`)}
	}
	manufacturing := func(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) error {
		return storeProductManufacturingRow(ctx, tx, account, productID, ordinal, revision, body, stages)
	}
	return productManufacturing.replaceChildLinks(ctx, tx, account, id, revision, revision, rows, manufacturing)
}

// childLinkWriter upserts one row of a child collection without an Olist
// identity, keyed by (account_id, parent, ordinal).
type childLinkWriter func(context.Context, Tx, string, int64, int64, int64, []byte) error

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
	var variants []json.RawMessage
	if raw := product["variacoes"]; raw != nil && json.Unmarshal(raw, &variants) != nil {
		return nil, errors.New("invalid product variants")
	}
	reads := make([]RelatedRead, 0, len(variants))
	for _, variant := range variants {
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

func storeProductTagRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) error {
	tag, err := StoreReference(ctx, tx, account, Tags.Name, revision, body, false)
	if err != nil {
		return err
	}
	if tag == nil {
		return errors.New("invalid product tag")
	}
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_tags AS t
 (account_id,product_id,ordinal,raw,revision,synced_at,missed_scans,tag_id,tag_group_id,name,tag_group_name)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,$6,(SELECT id FROM replica.tag_groups
  WHERE account_id=$1 AND olist_id=(r->>'idGrupoTag')::bigint),r#>>'{nome}',r#>>'{nomeGrupoTag}'
 FROM (SELECT $4::jsonb r) s
 ON CONFLICT (account_id,product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,tag_id=excluded.tag_id,
 tag_group_id=excluded.tag_group_id,name=excluded.name,tag_group_name=excluded.tag_group_name
 WHERE replica.observation_is_current(t.revision,excluded.revision,NULL,NULL)`,
		account, productID, ordinal, body, revision, *tag)
	return err
}

func storeProductKitRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte) error {
	component, err := childProduct(ctx, tx, account, revision, body)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO replica.product_kit_items AS k
 (account_id,parent_product_id,ordinal,raw,revision,synced_at,missed_scans,product_id,quantity)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,$6,NULLIF(r#>>'{quantidade}','')::numeric
 FROM (SELECT $4::jsonb r) s
 ON CONFLICT (account_id,parent_product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,product_id=excluded.product_id,quantity=excluded.quantity
 WHERE replica.observation_is_current(k.revision,excluded.revision,NULL,NULL)`,
		account, productID, ordinal, body, revision, *component)
	return err
}

// storeProductManufacturingRow keeps one line of a production process. The
// steps belong to the parent, so every line copies them.
func storeProductManufacturingRow(ctx context.Context, tx Tx, account string, productID, ordinal, revision int64, body []byte, stages json.RawMessage) error {
	var component *int64
	var row fields
	if json.Unmarshal(body, &row) != nil || row == nil {
		return errors.New("invalid manufacturing row")
	}
	if row.nested("produto").id("id") > 0 {
		kept, err := childProduct(ctx, tx, account, revision, body)
		if err != nil {
			return err
		}
		component = kept
	}
	_, err := tx.Exec(ctx, `INSERT INTO replica.product_manufacturing AS m
 (account_id,parent_product_id,ordinal,raw,revision,synced_at,missed_scans,product_id,quantity,stages)
 SELECT $1,$2,$3,r,$5,statement_timestamp(),0,$6,NULLIF(r#>>'{quantidade}','')::numeric,$7
 FROM (SELECT $4::jsonb r) s
 ON CONFLICT (account_id,parent_product_id,ordinal) DO UPDATE SET raw=excluded.raw,revision=excluded.revision,
 synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0,product_id=excluded.product_id,
 quantity=excluded.quantity,stages=excluded.stages
 WHERE replica.observation_is_current(m.revision,excluded.revision,NULL,NULL)`,
		account, productID, ordinal, body, revision, component, stages)
	return err
}

// childProduct keeps the product that a kit line or a production line names.
func childProduct(ctx context.Context, tx Tx, account string, revision int64, body []byte) (*int64, error) {
	var row fields
	if json.Unmarshal(body, &row) != nil || row.nested("produto").id("id") <= 0 {
		return nil, errors.New("invalid product child")
	}
	product, err := StoreReference(ctx, tx, account, Products.Name, revision, row["produto"], false)
	if err != nil {
		return product, err
	}
	if product == nil {
		return nil, errors.New("invalid product child reference")
	}
	return product, nil
}
