package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// Products and services share one Olist ID space. Olist also returns a service
// on the /produtos routes, and its service detail route returns ordinary
// products. The replica keeps each record in one table. Only the services list
// and an item of type S establish that a record is a service.

const (
	ListServices = "ListarServicosAction"
	GetService   = "ObterServicoAction"

	// itemServiceType is the type of a service in an item object, where P is a
	// product. The type S of a product record means Simples and is never read
	// for this rule.
	itemServiceType = "S"
)

// HasNoServices is true for the account $1 when the replica can hold its whole
// product list: sweep publication counts and positions product rows, but a
// service has no product row. The service list item has a different shape.
const HasNoServices = "NOT EXISTS (SELECT FROM replica.services WHERE account_id=$1)"

// HoldsWholeList reports whether the stored rows can publish the list of r.
func (r Resource) HoldsWholeList(ctx context.Context, tx Tx, account string) (bool, error) {
	if r != Products {
		return true, nil
	}
	var whole bool
	err := tx.QueryRow(ctx, "SELECT "+HasNoServices, account).Scan(&whole)
	return whole, err
}

func isService(ctx context.Context, tx Tx, account string, id int64) (bool, error) {
	var found bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.services WHERE account_id=$1 AND olist_id=$2)`,
		account, id).Scan(&found)
	return found, err
}

// moveToService moves the product row of a stored service, with every link to
// it, to the service.
func moveToService(ctx context.Context, tx Tx, account string, id int64) error {
	_, err := tx.Exec(ctx, `SELECT replica.move_product_to_service($1,$2)`, account, id)
	return err
}

// storeServicePage saves a page of the services list, which establishes that
// its records are services.
func storeServicePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, _ bool) error {
	return Services.storeReferenceSweep(ctx, tx, account, page, revision, scan, referenceListID,
		func(ctx context.Context, tx Tx, account string, id, _ int64, _ []byte) error {
			return moveToService(ctx, tx, account, id)
		})
}

// storeServiceDetail updates a known service only. The detail route also
// answers an ordinary product, so a detail cannot add a service.
func storeServiceDetail(ctx context.Context, tx Tx, account string, id, revision int64, body []byte) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	known, err := isService(ctx, tx, account, id)
	if err != nil || !known {
		return err
	}
	return Services.StoreReferenceDetail(ctx, tx, account, id, revision, body)
}

// catalogueColumns are the link columns of a row that names a catalogue record.
var catalogueColumns = []string{"product_id", "service_id"}

// catalogueLink is the local key of the record that a row names. At most one
// key is set.
type catalogueLink struct{ product, service *int64 }

func (l catalogueLink) empty() bool { return l.product == nil && l.service == nil }

// keys returns the values in the order of catalogueColumns.
func (l catalogueLink) keys() []*int64 { return []*int64{l.product, l.service} }

// itemType reads the type of an item object or of the record that it embeds.
func itemType(body []byte) string {
	var item struct {
		Type string `json:"tipo"`
	}
	_ = json.Unmarshal(body, &item)
	return item.Type
}

// storeCatalogueReference keeps the product or the service that one row names,
// and creates its reference row when the record is not replicated yet. kind is
// the item type, or empty when the payload has none. A known service stays a
// service, whatever the type says.
func storeCatalogueReference(ctx context.Context, tx Tx, account string, revision int64, value decoded.Reference, kind string) (catalogueLink, error) {
	var link catalogueLink
	var err error
	if value.ID() <= 0 {
		link.product, err = StoreReference(ctx, tx, account, Products.Name, revision, value, false)
		return link, err
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return link, err
	}
	if kind != itemServiceType {
		if kind == "P" && itemType(value.Body()) == kind {
			var item fields
			if err := json.Unmarshal(value.Body(), &item); err != nil {
				return link, err
			}
			delete(item, "tipo")
			body, err := json.Marshal(item)
			if err != nil {
				return link, err
			}
			value, err = decoded.ReferenceOf(body)
			if err != nil {
				return link, err
			}
		}
		// The product store returns no row for a known service.
		link.product, err = StoreReference(ctx, tx, account, Products.Name, revision, value, false)
		if err != nil || link.product != nil {
			return link, err
		}
	}
	link.service, err = StoreReference(ctx, tx, account, Services.Name, revision, value, false)
	if err == nil && link.service == nil {
		err = telemetry.NewCause("unknown catalogue reference")
	}
	if err != nil {
		return link, err
	}
	return link, moveToService(ctx, tx, account, value.ID())
}

// catalogueAssignment keeps both keys when the observation omits its field, and
// replaces both together when it carries it.
func catalogueAssignment(alias, payload string, path ...string) string {
	return referenceAssignment(alias, catalogueColumns[0], payload, path...) + "," +
		referenceAssignment(alias, catalogueColumns[1], payload, path...)
}

// catalogueObserved is catalogueAssignment for a writer that passes the
// presence of the reference as a parameter.
func catalogueObserved(alias, present string) string {
	assignment := func(column string) string {
		return column + "=CASE WHEN " + present + " THEN excluded." + column + " ELSE " + alias + "." + column + " END"
	}
	return assignment(catalogueColumns[0]) + "," + assignment(catalogueColumns[1])
}

// catalogueDependency adds the product detail that an item needs. An item of
// type S names a service, whose detail the services sync loads.
func catalogueDependency(add func(string, json.RawMessage), product json.RawMessage) {
	if itemType(product) != itemServiceType {
		add(Products.Name, product)
	}
}

// DecodeCategoryTree accepts one root or an array of roots. StoreCategoryTreePage
// walks the roots again to rebuild parent keys.
func DecodeCategoryTree(body []byte, limit, offset int64) (page ListPage, failure error) {
	defer func() { failure = responseShapeFailure(failure, body) }()
	if offset != 0 {
		return page, telemetry.NewCause("invalid category tree offset")
	}
	body = bytes.TrimSpace(body)
	switch {
	case bytes.HasPrefix(body, []byte("{")):
		page.Items = []json.RawMessage{body}
	case bytes.HasPrefix(body, []byte("[")):
		if err := json.Unmarshal(body, &page.Items); err != nil {
			return page, telemetry.WrapCause("invalid array of category roots", err)
		}
	default:
		return page, telemetry.NewCause("expected a category root or an array of roots")
	}
	seen := make(map[int64]bool)
	for _, root := range page.Items {
		count, err := countCategoryNodes(root, seen)
		if err != nil {
			return page, err
		}
		page.Page.Total += count
	}
	page.Page.Limit = limit
	return page, nil
}

func countCategoryNodes(body []byte, seen map[int64]bool) (int64, error) {
	node, err := decodeObject(body, telemetry.NewCause("invalid or duplicate category"))
	if err != nil {
		return 0, err
	}
	key, err := olistReference(body)
	if err != nil || key.ID() <= 0 || seen[key.ID()] {
		return 0, telemetry.NewCause("invalid or duplicate category")
	}
	seen[key.ID()] = true
	children, err := categoryChildren(node)
	if err != nil {
		return 0, err
	}
	var total int64 = 1
	for _, child := range children.Rows() {
		count, err := countCategoryNodes(child, seen)
		if err != nil {
			return 0, err
		}
		total += count
	}
	return total, nil
}

const categoryChildrenKey = "filhas"

func categoryChildren(node fields) (decoded.Collection, error) {
	return node.collection(categoryChildrenKey)
}

func (r Resource) storeCataloguePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, incremental bool) error {
	if r != Brands && r != TagGroups && r != Tags {
		return telemetry.NewCause("unknown catalogue resource")
	}
	if err := r.storeStandaloneReferencePage(ctx, tx, account, page, revision, scan, incremental); err != nil {
		return err
	}
	for _, body := range page.Items {
		var item fields
		if json.Unmarshal(body, &item) != nil {
			return telemetry.NewCause("invalid catalogue item")
		}
		switch r {
		case Brands:
			if err := storeBrandFields(ctx, tx, account, item.id("id"), revision, body, "list_revision"); err != nil {
				return err
			}
		case Tags:
			if err := storeTagFields(ctx, tx, account, item.id("id"), revision, body, "list_revision"); err != nil {
				return err
			}
		}
	}
	return nil
}

func storeBrandFields(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, guard string) error {
	_, err := tx.Exec(ctx, `UPDATE replica.brands SET description=$3::jsonb->>'descricao'
 WHERE account_id=$1 AND olist_id=$2 AND `+guard+`=$4`, account, id, body, revision)
	return err
}

const (
	tagGroupColumn = "tag_group_id"
	tagGroupKey    = "idGrupoTag"
)

func storeTagFields(ctx context.Context, tx Tx, account string, id, revision int64, body []byte, guard string) error {
	var item fields
	if json.Unmarshal(body, &item) != nil {
		return telemetry.NewCause("invalid tag")
	}
	var applied bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.tags
 WHERE account_id=$1 AND olist_id=$2 AND `+guard+`=$3)`, account, id, revision).Scan(&applied); err != nil {
		return err
	}
	if !applied {
		return nil
	}
	groupRef, err := olistReference(item[tagGroupKey])
	if err != nil {
		return err
	}
	groupBody := groupRef.Body()
	if groupBody != nil {
		// The tag names its group: keep the name with the identity so that the
		// group row carries it.
		record, err := decodeObject(groupBody, telemetry.NewCause("invalid tag group"))
		if err != nil {
			return err
		}
		name := item["grupo"]
		if len(name) == 0 {
			name = item["nomeGrupoTag"]
		}
		if len(name) != 0 {
			record["nome"] = name
		}
		if groupBody, err = json.Marshal(record); err != nil {
			return err
		}
	}
	groupValue, err := decoded.ReferenceOf(groupBody)
	if err != nil {
		return err
	}
	group, err := StoreReference(ctx, tx, account, TagGroups.Name, revision, groupValue, false)
	if err != nil {
		return err
	}
	if !groupRef.Present() {
		return nil
	}
	_, err = tx.Exec(ctx, `UPDATE replica.tags SET `+tagGroupColumn+`=$3
 WHERE account_id=$1 AND olist_id=$2 AND `+guard+`=$4`, account, id, group, revision)
	return err
}

const categoryTreeParentColumn = "parent_category_id"

func (r Resource) storeCategoryTreePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, incremental bool) error {
	if r != ProductCategories || page.Page.Offset != 0 || incremental {
		return telemetry.NewCause("invalid category tree page")
	}
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	type link struct{ id, parent int64 }
	var links []link
	seen := make(map[int64]bool)
	var position int64
	var walk func([]byte, int64, string) error
	walk = func(body []byte, parent int64, path string) error {
		node, err := decodeObject(body, telemetry.NewCause("invalid category"))
		if err != nil {
			return err
		}
		key, err := olistReference(body)
		if err != nil || key.ID() <= 0 || seen[key.ID()] {
			return telemetry.NewCause("invalid or duplicate category")
		}
		id := key.ID()
		seen[id] = true
		var name string
		_ = json.Unmarshal(node["nome"], &name)
		if name == "" {
			_ = json.Unmarshal(node["descricao"], &name)
		}
		switch {
		case name == "" || parent != 0 && path == "":
			path = ""
		case path == "":
			path = name
		default:
			path += "->" + name
		}
		if _, err := tx.Exec(ctx, `INSERT INTO replica.product_categories AS p
 (account_id,olist_id,list_item,revision,list_revision,description,detail_pending,`+categoryTreeParentColumn+`,full_path)
 SELECT $1,$2,$3,$4,$4,COALESCE(r->>'descricao',r->>'nome'),true,NULL,NULLIF($5,'')
 FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,description=COALESCE(excluded.description,p.description),full_path=COALESCE(excluded.full_path,p.full_path),
  `+categoryTreeParentColumn+`=NULL,
  detail_pending=p.detail_pending OR (p.revision<excluded.revision AND
   (p.detail IS NULL OR p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)),
  reference_item=CASE WHEN p.detail IS NULL OR p.deleted_at IS NOT NULL THEN NULL ELSE p.reference_item END,
  revision=CASE WHEN p.detail IS NULL OR p.deleted_at IS NOT NULL THEN excluded.revision ELSE p.revision END,
  synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0
 WHERE (p.deleted_at IS NULL OR p.revision<excluded.revision)
  AND replica.observation_is_current(COALESCE(p.list_revision,0),excluded.list_revision,NULL,NULL)`, account, id, body, revision, path); err != nil {
			return err
		}
		if scan != 0 {
			if err := r.setPosition(ctx, tx, account, id, scan, position); err != nil {
				return err
			}
		}
		position++
		links = append(links, link{id, parent})
		children, err := categoryChildren(node)
		if err != nil {
			return err
		}
		for _, child := range children.Rows() {
			if err := walk(child, id, path); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range page.Items {
		if err := walk(root, 0, ""); err != nil {
			return err
		}
	}
	if position != page.Page.Total {
		return telemetry.NewCause("category tree count changed")
	}
	for _, link := range links {
		if link.parent == 0 {
			if _, err := tx.Exec(ctx, `UPDATE replica.product_categories SET `+categoryTreeParentColumn+`=NULL
  WHERE account_id=$1 AND olist_id=$2 AND list_revision=$3`, account, link.id, revision); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE replica.product_categories child SET `+categoryTreeParentColumn+`=parent.id
 FROM replica.product_categories parent
 WHERE child.account_id=$1 AND child.olist_id=$2 AND child.list_revision=$4
  AND parent.account_id=$1 AND parent.olist_id=$3`, account, link.id, link.parent, revision); err != nil {
			return err
		}
	}
	return nil
}

func storeProductCatalogueReferences(ctx context.Context, tx Tx, account string, revision int64, body []byte) error {
	var product fields
	if json.Unmarshal(body, &product) != nil {
		return telemetry.NewCause("invalid product detail")
	}
	brandRef, err := olistReference(product["marca"])
	if err != nil {
		return err
	}
	parentRef, err := olistReference(product["produtoPai"])
	if err != nil {
		return err
	}
	categoryRef, err := olistReference(product["categoria"])
	if err != nil {
		return err
	}
	brand, err := StoreReference(ctx, tx, account, Brands.Name, revision, brandRef, false)
	if err != nil {
		return err
	}
	category, err := StoreReference(ctx, tx, account, ProductCategories.Name, revision, categoryRef, false)
	if err != nil {
		return err
	}
	// Olist can return the variant itself as produtoPai. The detail keeps that ID.
	if parentRef.ID() == product.id("id") {
		parentRef, err = olistReference(json.RawMessage("null"))
		if err != nil {
			return err
		}
	}
	parent, err := StoreReference(ctx, tx, account, Products.Name, revision, parentRef, false)
	if err != nil {
		return err
	}
	tags, err := product.collection("tags")
	if err != nil {
		return err
	}
	refs, _, err := uniqueReferences(tags.Rows())
	if err != nil {
		return err
	}
	for _, value := range refs {
		if _, err := StoreReference(ctx, tx, account, Tags.Name, revision, value, false); err != nil {
			return err
		}
	}
	// An absent brand or category keeps the stored link; a present 0 clears it.
	var assignments []string
	args := []any{account, product.id("id"), revision}
	if brandRef.Present() {
		args = append(args, brand)
		assignments = append(assignments, "brand_id=$"+strconv.Itoa(len(args)))
	}
	if categoryRef.Present() {
		args = append(args, category)
		assignments = append(assignments, "product_category_id=$"+strconv.Itoa(len(args)))
	}
	if parentRef.Present() {
		args = append(args, parent)
		assignments = append(assignments, "parent_product_id=$"+strconv.Itoa(len(args)))
	}
	if len(assignments) == 0 {
		return nil
	}
	_, err = tx.Exec(ctx, `UPDATE replica.products SET `+strings.Join(assignments, ",")+`
 WHERE account_id=$1 AND olist_id=$2 AND revision=$3`, args...)
	return err
}

func storeCategoryDetailReferences(ctx context.Context, tx Tx, account string, upstreamID int64, revision int64, body []byte) error {
	var category fields
	if json.Unmarshal(body, &category) != nil {
		return telemetry.NewCause("invalid category detail")
	}
	// The parent arrives as a record, with a numeric or a text identity: the
	// shared decoder normalizes it before the store reads it (0109 review).
	parent, err := olistReference(category["categoriaPai"])
	if err != nil {
		return err
	}
	parentID := parent.ID()
	if parentID == upstreamID {
		return telemetry.NewCause("category cannot be its own parent")
	}
	if parentID > 0 {
		if _, err := StoreReference(ctx, tx, account, ProductCategories.Name, revision, parent, false); err != nil {
			return err
		}
	}
	// A category that does not carry the key keeps the stored parent; a present 0
	// makes it a root.
	if parent.Present() {
		if _, err := tx.Exec(ctx, `UPDATE replica.product_categories SET `+categoryTreeParentColumn+`=
 (SELECT id FROM replica.product_categories WHERE account_id=$1 AND olist_id=$2)
 WHERE account_id=$1 AND olist_id=$3 AND revision=$4`, account, parentID, upstreamID, revision); err != nil {
			return err
		}
	}
	children, err := categoryChildren(category)
	if err != nil {
		return err
	}
	if !children.Present() {
		return nil
	}
	seen := map[int64]bool{upstreamID: true}
	var walk func([]json.RawMessage, int64) error
	walk = func(nodes []json.RawMessage, parent int64) error {
		for _, body := range nodes {
			node, err := decodeObject(body, telemetry.NewCause("invalid category child"))
			if err != nil {
				return err
			}
			key, err := olistReference(body)
			if err != nil || key.ID() <= 0 || seen[key.ID()] {
				return telemetry.NewCause("invalid or duplicate category child")
			}
			id := key.ID()
			seen[id] = true
			if _, err := StoreReference(ctx, tx, account, ProductCategories.Name, revision, key, false); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE replica.product_categories SET `+categoryTreeParentColumn+`=
  (SELECT id FROM replica.product_categories WHERE account_id=$1 AND olist_id=$3)
  WHERE account_id=$1 AND olist_id=$2 AND revision=$4`, account, id, parent, revision)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			children, err := categoryChildren(node)
			if err != nil {
				return err
			}
			if err := walk(children.Rows(), id); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(children.Rows(), upstreamID)
}

const (
	ListBrands       = "ListarMarcasAction"
	ListCategoryTree = "ListarArvoreCategoriasAction"
	GetCategory      = "ObterCategoriaAction"
	ListTagGroups    = "ListarGruposTagsAction"
	ListTags         = "ListarTagsAction"
)

var (
	Brands            = Resource{Name: "brands", Label: "Brands", Cadence: cadenceReference}
	ProductCategories = Resource{Name: "product_categories", Label: "Product Categories", Cadence: cadenceReference}
	TagGroups         = Resource{Name: "tag_groups", Label: "Tag Groups", Cadence: cadenceReference}
	Tags              = Resource{Name: "tags", Label: "Tags", Cadence: cadenceReference}
)

func brandSpecs() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: Brands, Reference: true, typedFields: []typedField{{column: "name", detailPath: "nome"}, {column: "description", detailPath: "descricao"}}, ListOperation: ListBrands,
			DecodePage: decodeReferencePage, StorePage: Brands.storeCataloguePage,
		},
		{
			Resource: ProductCategories, Reference: true, typedFields: []typedField{
				descriptionWithEmbeddedName,
				{column: "full_path", detailPath: "caminhoCompleto"},
			}, ListOperation: ListCategoryTree, Unpaginated: true,
			DecodePage: DecodeCategoryTree, StorePage: ProductCategories.storeCategoryTreePage,
			Detail: DetailPolicy{
				Operation: GetCategory, PendingPredicate: detailPending,
				MissingFields: ",detail_loaded=false,detail_pending=false", Store: ProductCategories.StoreReferenceDetail,
			},
			Relations:          []ResourceRelation{{categoryTreeParentColumn, ProductCategories}},
			listReferencePaths: map[string]string{categoryTreeParentColumn: categoryChildrenKey},
		},
		{
			Resource: TagGroups, Reference: true, typedFields: []typedField{{column: "name", detailPath: "nome"}}, ListOperation: ListTagGroups,
			DecodePage: decodeReferencePage, StorePage: TagGroups.storeCataloguePage,
		},
		{
			Resource: Tags, Reference: true, typedFields: []typedField{{column: "name", detailPath: "nome"}}, ListOperation: ListTags,
			DecodePage: decodeReferencePage, StorePage: Tags.storeCataloguePage,
			Relations: []ResourceRelation{{tagGroupColumn, TagGroups}}, listReferencePaths: map[string]string{tagGroupColumn: tagGroupKey},
		},
	}
}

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
	{column: "current_balance", cast: "numeric", detailPath: "saldoAtual"},
	{column: "previous_balance", cast: "numeric", detailPath: "saldoAnterior"},
	{column: "cost_price_amount", cast: "numeric", detailPath: "precoCusto"},
	{column: "average_cost_amount", cast: "numeric", detailPath: "custoMedio"},
	{column: "sales_price_amount", cast: "numeric", detailPath: "precoVenda"},
	{column: "recoverable_tax_amount", cast: "numeric", detailPath: "impostosRecuperaveis"},
}

func productChildSpecs() []ResourceSpec {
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
			authoritativeObservation, productManufacturingStages.snapshotWriter(scalarRows)); err != nil {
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

var storeProductManufacturingRow = productManufacturing.ordinalRow(telemetry.NewCause("invalid product child"), snapshotRows, catalogueRow("produto"))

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

// Products covers the standalone list and details.
var Products = Resource{Name: ProductsName, Label: "Products", Cadence: cadenceChanges}

func productSpec() ResourceSpec {
	return ResourceSpec{
		Resource: Products, Reference: true, typedFields: []typedField{
			{column: "description", detailPath: "descricao"},
			{column: "sku", detailPath: "sku", transform: skuKey},
			productStatusCodes.letterStatus(),
			productTypeCodes.textField(typedField{column: "type", detailPath: "tipo", enum: schemaProperties + "ObterProdutoModelResponse/properties/tipo"}),
			{column: "price_amount", cast: "numeric", detailPath: "precos,preco"},
			{column: "variant_grid", cast: "jsonb", detailPath: "grade", detailOnly: true},
		}, Collections: []Collection{
			{Child: productAttachments, Column: "attachments"},
			{Child: productTags, Column: "tags"},
			{Child: productKitItems, Column: "kit_items"},
			{Child: productManufacturing, Column: "manufacturing_items"},
			{Child: productSuppliers, Column: "suppliers"},
			{Child: productManufacturingStages, Column: "manufacturing_stages"},
		}, ListOperation: ListProducts, UpdateFilter: "dataAlteracao", UpdateLayout: time.DateTime,
		DecodePage: DecodeContactProductPage, StorePage: Products.StoreReferencePage,
		Detail: DetailPolicy{Operation: GetProduct, PendingPredicate: detailPending,
			PendingDate: updatedAt, MissingFields: ",detail_loaded=false", Store: storeProductDetail,
			Children: []string{productCosts.Name, productChangeLogs.Name}},
		Relations: []ResourceRelation{{"brand_id", Brands}, {"product_category_id", ProductCategories}, {"parent_product_id", Products}},
	}
}
