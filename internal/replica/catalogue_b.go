package replica

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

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
	var node fields
	if json.Unmarshal(body, &node) != nil || node.id("id") <= 0 || seen[node.id("id")] {
		return 0, telemetry.NewCause("invalid or duplicate category")
	}
	seen[node.id("id")] = true
	children, err := categoryChildren(node)
	if err != nil {
		return 0, err
	}
	var total int64 = 1
	for _, child := range children {
		count, err := countCategoryNodes(child, seen)
		if err != nil {
			return 0, err
		}
		total += count
	}
	return total, nil
}

const categoryChildrenKey = "filhas"

func categoryChildren(node fields) ([]json.RawMessage, error) {
	var children []json.RawMessage
	if data := node[categoryChildrenKey]; data != nil && json.Unmarshal(data, &children) != nil {
		return nil, telemetry.NewCause("invalid category children")
	}
	return children, nil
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
	groupID := item.id(tagGroupKey)
	if groupID > 0 {
		name := item["grupo"]
		if len(name) == 0 {
			name = item["nomeGrupoTag"]
		}
		group, err := json.Marshal(fields{"id": item[tagGroupKey], "nome": name})
		if err != nil {
			return err
		}
		if _, err := StoreReference(ctx, tx, account, TagGroups.Name, revision, group, false); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE replica.tags SET "group"=$3::jsonb->>'grupo',
 tag_group_name=COALESCE($3::jsonb->>'nomeGrupoTag',$3::jsonb->>'grupo'),
 `+tagGroupColumn+`=(SELECT id FROM replica.tag_groups WHERE account_id=$1 AND olist_id=$4)
 WHERE account_id=$1 AND olist_id=$2 AND `+guard+`=$5`, account, id, body, groupID, revision)
	return err
}

const categoryTreeParentColumn = "product_category_id"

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
	var walk func([]byte, int64) error
	walk = func(body []byte, parent int64) error {
		var node fields
		if json.Unmarshal(body, &node) != nil {
			return telemetry.NewCause("invalid category")
		}
		id := node.id("id")
		if id <= 0 || seen[id] {
			return telemetry.NewCause("invalid or duplicate category")
		}
		seen[id] = true
		if scan == 0 {
			if err := r.invalidateOrdering(ctx, tx, account, id, body, revision); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO replica.product_categories AS p
 (account_id,olist_id,list_item,raw,revision,list_revision,name,description,detail_pending,product_category_id)
 SELECT $1,$2,$3,$3,$4,$4,COALESCE(r->>'nome',r->>'descricao'),r->>'descricao',true,NULL
 FROM (SELECT $3::jsonb r) s
 ON CONFLICT (account_id,olist_id) DO UPDATE SET
  list_item=excluded.list_item,list_revision=excluded.list_revision,name=excluded.name,description=excluded.description,
  `+categoryTreeParentColumn+`=NULL,
  detail_pending=p.detail_pending OR (p.revision<excluded.revision AND
   (p.detail IS NULL OR p.deleted_at IS NOT NULL OR p.list_item IS DISTINCT FROM excluded.list_item)),
  raw=CASE WHEN p.detail IS NULL OR p.deleted_at IS NOT NULL THEN excluded.raw ELSE p.raw END,
  revision=CASE WHEN p.detail IS NULL OR p.deleted_at IS NOT NULL THEN excluded.revision ELSE p.revision END,
  synced_at=excluded.synced_at,deleted_at=NULL,missed_scans=0
 WHERE (p.deleted_at IS NULL OR p.revision<excluded.revision)
  AND replica.observation_is_current(COALESCE(p.list_revision,0),excluded.list_revision,NULL,NULL)`, account, id, body, revision); err != nil {
			return err
		}
		if scan != 0 {
			if err := r.setPosition(ctx, tx, account, id, scan, position, 0, body, ""); err != nil {
				return err
			}
		}
		position++
		links = append(links, link{id, parent})
		children, err := categoryChildren(node)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := walk(child, id); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range page.Items {
		if err := walk(root, 0); err != nil {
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
	brand, category := product.nested("marca"), product.nested("categoria")
	if brand.id("id") > 0 {
		if _, err := StoreReference(ctx, tx, account, Brands.Name, revision, product["marca"], false); err != nil {
			return err
		}
	}
	if category.id("id") > 0 {
		if _, err := StoreReference(ctx, tx, account, ProductCategories.Name, revision, product["categoria"], false); err != nil {
			return err
		}
	}
	var tags []json.RawMessage
	if data := product["tags"]; data != nil && json.Unmarshal(data, &tags) != nil {
		return telemetry.NewCause("invalid product tags")
	}
	seen := make(map[int64]bool)
	for _, body := range tags {
		id := ReferenceID(body)
		if id <= 0 || seen[id] {
			return telemetry.NewCause("invalid or duplicate product tag")
		}
		seen[id] = true
		if _, err := StoreReference(ctx, tx, account, Tags.Name, revision, body, false); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE replica.products SET
 brand_id=(SELECT id FROM replica.brands WHERE account_id=$1 AND olist_id=$2),
 product_category_id=(SELECT id FROM replica.product_categories WHERE account_id=$1 AND olist_id=$3)
 WHERE account_id=$1 AND olist_id=$4 AND revision=$5`, account, brand.id("id"), category.id("id"), product.id("id"), revision)
	return err
}

func storeCategoryDetailReferences(ctx context.Context, tx Tx, account string, upstreamID int64, revision int64, body []byte) error {
	var category fields
	if json.Unmarshal(body, &category) != nil {
		return telemetry.NewCause("invalid category detail")
	}
	parent := category.nested("categoriaPai")
	parentID := parent.id("id")
	if parentID == upstreamID {
		return telemetry.NewCause("category cannot be its own parent")
	}
	if parentID > 0 {
		parentBody := category["categoriaPai"]
		if _, err := StoreReference(ctx, tx, account, ProductCategories.Name, revision, parentBody, false); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE replica.product_categories SET
 name=COALESCE($3::jsonb->>'nome',$3::jsonb->>'descricao')
 WHERE account_id=$1 AND olist_id=$2 AND revision=$4`, account, parentID, parentBody, revision); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE replica.product_categories SET product_category_id=
 (SELECT id FROM replica.product_categories WHERE account_id=$1 AND olist_id=$2)
 WHERE account_id=$1 AND olist_id=$3 AND revision=$4`, account, parentID, upstreamID, revision); err != nil {
		return err
	}
	children, err := categoryChildren(category)
	if err != nil {
		return err
	}
	seen := map[int64]bool{upstreamID: true}
	var walk func([]json.RawMessage, int64) error
	walk = func(nodes []json.RawMessage, parent int64) error {
		for _, body := range nodes {
			var node fields
			if json.Unmarshal(body, &node) != nil {
				return telemetry.NewCause("invalid category child")
			}
			id := node.id("id")
			if id <= 0 || seen[id] {
				return telemetry.NewCause("invalid or duplicate category child")
			}
			seen[id] = true
			if _, err := StoreReference(ctx, tx, account, ProductCategories.Name, revision, body, false); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE replica.product_categories SET product_category_id=
  (SELECT id FROM replica.product_categories WHERE account_id=$1 AND olist_id=$3),
 name=COALESCE($5::jsonb->>'nome',$5::jsonb->>'descricao')
  WHERE account_id=$1 AND olist_id=$2 AND revision=$4`, account, id, parent, revision, body)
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
			if err := walk(children, id); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(children, upstreamID)
}
