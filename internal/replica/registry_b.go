package replica

import "time"

const (
	ListBrands       = "ListarMarcasAction"
	ListCategoryTree = "ListarArvoreCategoriasAction"
	GetCategory      = "ObterCategoriaAction"
	ListTagGroups    = "ListarGruposTagsAction"
	ListTags         = "ListarTagsAction"
)

var (
	Brands            = Resource{Name: "brands", Label: "Brands", Interval: 15 * time.Minute}
	ProductCategories = Resource{Name: "product_categories", Label: "Product Categories", Interval: 15 * time.Minute}
	TagGroups         = Resource{Name: "tag_groups", Label: "Tag Groups", Interval: 15 * time.Minute}
	Tags              = Resource{Name: "tags", Label: "Tags", Interval: 15 * time.Minute}
)

func parityGroupB() []ResourceSpec {
	return []ResourceSpec{
		{
			Resource: Brands, Reference: true, typedFields: []typedField{{column: "name", detailPath: "nome"}, {column: "description", detailPath: "descricao"}}, ListOperation: ListBrands,
			DecodePage: decodeReferencePage, StorePage: Brands.storeCataloguePage,
		},
		{
			Resource: ProductCategories, Reference: true, typedFields: []typedField{
				{column: "name", detailPath: "descricao", listPath: "nome"},
				{column: "description", detailPath: "descricao", listPath: "descricao"},
				{column: "full_path", detailPath: "caminhoCompleto", listPath: "caminhoCompleto"},
			}, ListOperation: ListCategoryTree, Unpaginated: true,
			DecodePage: DecodeCategoryTree, StorePage: ProductCategories.storeCategoryTreePage,
			Detail: DetailPolicy{
				Operation: GetCategory, PendingPredicate: detailPending, OrderBy: "olist_id",
				MissingFields: ",detail_loaded=false,detail_pending=false", Store: ProductCategories.StoreReferenceDetail, Refresh: standardDetailRefresh,
			},
			Relations:          []ResourceRelation{{categoryTreeParentColumn, ProductCategories}},
			listReferencePaths: map[string]string{categoryTreeParentColumn: categoryChildrenKey},
		},
		{
			Resource: TagGroups, Reference: true, ListOperation: ListTagGroups,
			DecodePage: decodeReferencePage, StorePage: TagGroups.storeCataloguePage,
		},
		{
			Resource: Tags, Reference: true, ListOperation: ListTags,
			DecodePage: decodeReferencePage, StorePage: Tags.storeCataloguePage,
			Relations: []ResourceRelation{{tagGroupColumn, TagGroups}}, listReferencePaths: map[string]string{tagGroupColumn: tagGroupKey},
		},
	}
}
