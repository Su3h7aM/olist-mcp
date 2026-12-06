package replica

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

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
	return Services.table().StoreReferenceDetail(ctx, tx, account, id, revision, body)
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
func catalogueAssignment(alias, payload, path string) string {
	return referenceAssignment(alias, catalogueColumns[0], payload, path) + "," +
		referenceAssignment(alias, catalogueColumns[1], payload, path)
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

const tagGroupKey = "idGrupoTag"

// readTagGroup reads the group of a tag. The tag names its group, so the name
// stays with the identity and the group row carries it.
func readTagGroup(item fields) (decoded.Reference, error) {
	group, err := olistReference(item[tagGroupKey])
	if err != nil || group.Body() == nil {
		return group, err
	}
	body, err := decodeObject(group.Body(), telemetry.NewCause("invalid tag group"))
	if err != nil {
		return group, err
	}
	name := item["grupo"]
	if len(name) == 0 {
		name = item["nomeGrupoTag"]
	}
	if len(name) != 0 {
		body["nome"] = name
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return group, err
	}
	return olistReference(encoded)
}

func catalogueTables() []*Table {
	// The list of a brand clears a description that it omits.
	brandDescription := typedField{column: "description", detailPath: "descricao"}
	tags := &Table{Resource: Tags, Reference: true, typedFields: nameField, ListOperation: ListTags, held: holdList,
		Relations: []ResourceRelation{ref("tag_group_id", TagGroups, tagGroupKey).readBy(readTagGroup)}}
	tags.stored = tags.link
	categories := referenceDetail(GetCategory)
	categories.MissingFields = ",detail_loaded=false,detail_pending=false"
	return []*Table{
		{Resource: Brands, Reference: true, ListOperation: ListBrands, held: holdList,
			typedFields: columns(nameField, one(brandDescription), one(brandDescription.written(customAlways)))},
		{Resource: ProductCategories, Reference: true, ListOperation: ListCategoryTree, Unpaginated: true, Detail: categories,
			typedFields: columns(one(descriptionWithEmbeddedName), text("full_path:caminhoCompleto")),
			DecodePage:  DecodeCategoryTree, StorePage: storeCategoryTreePage, stored: storeCategoryDetailReferences,
			Relations: []ResourceRelation{ref(categoryTreeParentColumn, ProductCategories, categoryChildrenKey)}},
		{Resource: TagGroups, Reference: true, typedFields: nameField, ListOperation: ListTagGroups},
		tags,
	}
}

const categoryTreeParentColumn = "parent_category_id"

func storeCategoryTreePage(ctx context.Context, tx Tx, account string, page ListPage, revision, scan int64, incremental bool) error {
	if page.Page.Offset != 0 || incremental {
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
			if err := ProductCategories.setPosition(ctx, tx, account, id, scan, position); err != nil {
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

func storeCategoryDetailReferences(ctx context.Context, tx Tx, r record) error {
	if !r.detail {
		return nil
	}
	account, upstreamID, revision, category := r.account, r.id, r.revision, r.item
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
	// line. The row writers use the same field as the read model, so the live
	// decimal comma reaches both (0109 rule 3).
	productQuantity = numeric("quantity:quantidade")
)

func productChildTables() []*Table {
	product := rel("product_id", Products)
	child := func(r Resource, fields []typedField) *Table {
		return &Table{Resource: r, Parent: Products, typedFields: fields, Relations: []ResourceRelation{product}}
	}
	// The parent relation comes first: ParentColumn names it (D0073).
	component := func(r Resource, operation string) *Table {
		return &Table{Resource: r, Key: KeyPosition, Parent: Products, typedFields: productQuantity,
			Relations:       relations(rel("parent_product_id", Products), catalogueRefs("produto")),
			ChildOperations: []string{operation}, invalid: telemetry.NewCause("invalid product child")}
	}
	costs := child(productCosts, columns(dates("date:data"), numeric("current_balance:saldoAtual previous_balance:saldoAnterior"+
		" cost_price_amount:precoCusto average_cost_amount:custoMedio sales_price_amount:precoVenda recoverable_tax_amount:impostosRecuperaveis")))
	costs.ChildOperations = []string{ListProductVariantCosts}
	costs.Detail = DetailPolicy{Operation: ListProductCosts, StoreChild: productCosts.storeProductChild}
	tags := child(productTags, nil)
	tags.Key, tags.Relations, tags.ChildOperations = KeyPosition, append(tags.Relations, rel("tag_id", Tags)), []string{GetProductTags}
	manufacturing := component(productManufacturing, GetProductManufacturing)
	manufacturing.rows = snapshotRows
	suppliers := child(productSuppliers, text("supplier_product_code:codigoProdutoNoFornecedor"))
	suppliers.Key, suppliers.rows, suppliers.invalid = KeyPosition, snapshotRows, telemetry.NewCause("invalid product supplier")
	suppliers.Relations = append(suppliers.Relations, rel("supplier_contact_id", Contacts).readBy(readSupplier).asName())
	stages := child(productManufacturingStages, []typedField{{column: "description"}})
	stages.Key, stages.rows = KeyPosition, snapshotRows|scalarRows
	attachments := child(productAttachments, columns(text("url"), booleans("external:externo")))
	attachments.ChildOperations = []string{GetProductAttachments}
	logs := child(productChangeLogs, columns(
		text("user_name:nomeUsuario action:acao origin:origem origin_description:descricaoOrigem"),
		typed("timestamptz", "occurred_at:dataHora")))
	logs.Detail = DetailPolicy{Operation: ListProductChangeLogs, StoreChild: productChangeLogs.storeProductChild}
	return []*Table{costs, tags, component(productKitItems, GetProductKit), manufacturing, suppliers, stages, attachments, logs}
}

// identifyChild returns the fields and the Olist identity of one child record.
func identifyChild(body []byte) (fields, int64, error) {
	return decodeIdentified(body, telemetry.NewCause("invalid child identity"))
}

// uniqueRows keeps the first row of each identity. Olist can repeat an entry
// unchanged in one detail: the detail keeps both, and the child stores it once.
func uniqueRows(rows []json.RawMessage) ([]json.RawMessage, error) {
	_, unique, err := uniqueReferences(rows)
	return unique, err
}

func validStages(rows []json.RawMessage) ([]json.RawMessage, error) {
	for _, body := range rows {
		var description *string
		if json.Unmarshal(body, &description) != nil || description == nil {
			return nil, telemetry.NewCause("invalid manufacturing stage")
		}
	}
	return rows, nil
}

// readSupplier reads the contact of a supplier line. The product-specific code
// belongs to the line, not to the contact, and a line without a contact clears
// the one that its position held.
func readSupplier(item fields) (decoded.Reference, error) {
	contact, err := olistReference(item["id"])
	if err != nil || contact.ID() <= 0 {
		if err == nil {
			contact, err = olistReference(json.RawMessage("null"))
		}
		return contact, err
	}
	identity, err := json.Marshal(fields{"id": item["id"], "nome": item["nome"]})
	if err != nil {
		return contact, err
	}
	return olistReference(identity)
}

// childLinks of a product from its own route: the route answers one complete
// collection of the parent.
func (r Resource) storeProductChild(ctx context.Context, tx Tx, account string, productOlistID, parentRevision, revision int64, body []byte) error {
	if r.table().Parent != Products {
		return telemetry.NewCause("product child has no registered parent")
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
func storeProductVariants(ctx context.Context, tx Tx, r record) error {
	account, upstreamID, productID, revision, product := r.account, r.id, r.row, r.revision, r.item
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
		return false, telemetry.NewCause("invalid product tag")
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
	quantity := projectInsert(productQuantity)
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
 product_id=CASE WHEN $7 THEN excluded.product_id ELSE k.product_id END,
 service_id=CASE WHEN $7 THEN excluded.service_id ELSE k.service_id END,
 quantity=excluded.quantity
 WHERE replica.observation_is_current(k.revision,excluded.revision,NULL,NULL)
 AND ($7 OR k.deleted_at IS NULL)`,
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

// Products covers the standalone list and details.
var Products = Resource{Name: ProductsName, Label: "Products", Cadence: cadenceChanges}

// storeProductReferences keeps the rows that any stored product detail names,
// also one that a dependency loaded. Its other children belong to the stage.
func storeProductReferences(ctx context.Context, tx Tx, r record) error {
	if !r.detail {
		return nil
	}
	tags, err := r.item.collection("tags")
	if err != nil {
		return err
	}
	values, _, err := uniqueReferences(tags.Rows())
	if err != nil {
		return err
	}
	for _, value := range values {
		if _, err := StoreReference(ctx, tx, r.account, Tags.Name, r.revision, value, false); err != nil {
			return err
		}
	}
	return Products.table().link(ctx, tx, r)
}

// Olist can return the variant itself as produtoPai. The detail keeps that ID.
func readParentProduct(item fields) (decoded.Reference, error) {
	parent, err := olistReference(item["produtoPai"])
	if err == nil && parent.ID() == item.id("id") {
		return olistReference(json.RawMessage("null"))
	}
	return parent, err
}

func productTable() *Table {
	t := &Table{
		Resource: Products, Reference: true,
		typedFields: columns(
			text("description:descricao"),
			[]typedField{{column: "sku", detailPath: "sku", transform: skuKey}, productStatusCodes.letterStatus(), productTypeCodes.column("type", "tipo")},
			numeric("price_amount:precos,preco"),
			detailOnly(objects("variant_grid:grade")),
		),
		Collections: []Collection{
			{Child: productAttachments, Column: "attachments", path: "anexos", prepare: uniqueRows,
				keyed: &childCollection{detail: true, source: authoritativeObservation, identify: identifyChild}},
			{Child: productTags, Column: "tags", path: "tags", prepare: uniqueRows, write: storeProductTagRow},
			{Child: productKitItems, Column: "kit_items", path: "kit", write: storeProductKitRow},
			{Child: productSuppliers, Column: "suppliers", path: "fornecedores", strict: true, IDIsData: true},
			{Child: productManufacturingStages, Column: "manufacturing_stages", path: "producao,etapas", strict: true, IDIsData: true, prepare: validStages},
			{Child: productManufacturing, Column: "manufacturing_items", path: "producao,produtos"},
		},
		Relations: []ResourceRelation{
			detailRef("brand_id", Brands, "marca"),
			detailRef("product_category_id", ProductCategories, "categoria"),
			detailRef("parent_product_id", Products, "produtoPai").readBy(readParentProduct),
		},
		ListOperation: ListProducts, UpdateFilter: "dataAlteracao", UpdateLayout: time.DateTime,
		stored: storeProductReferences, hook: storeProductVariants,
	}
	t.StorePage = t.storeChangedPage
	t.Detail = referenceDetail(GetProduct)
	t.Detail.PendingDate, t.Detail.Store = updatedAt, t.storeStage
	t.Detail.Children = []string{productCosts.Name, productChangeLogs.Name}
	return t
}

func skuKey(value string) string { return "replica.sku_key(" + value + ")" }
