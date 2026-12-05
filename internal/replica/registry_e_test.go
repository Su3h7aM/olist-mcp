package replica

import (
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func TestParityGroupERegistry(t *testing.T) {
	for _, test := range []struct {
		resource    Resource
		parent      Resource
		relations   []ResourceRelation
		list        string
		childRoutes []string
	}{
		{productVariants, Products, []ResourceRelation{{"product_id", Products}}, "", nil},
		{productVariantCosts, productVariants, []ResourceRelation{{"product_variant_id", productVariants}}, "", []string{ListProductVariantCosts}},
		{productCosts, Products, []ResourceRelation{{"product_id", Products}}, ListProductCosts, nil},
		{productTags, Products, []ResourceRelation{{"product_id", Products}, {"tag_id", Tags}, {"tag_group_id", TagGroups}}, "", []string{GetProductTags}},
		{productKitItems, Products, []ResourceRelation{{"parent_product_id", Products}, {"product_id", Products}}, "", []string{GetProductKit}},
		{productManufacturing, Products, []ResourceRelation{{"parent_product_id", Products}, {"product_id", Products}}, "", []string{GetProductManufacturing}},
		{productAttachments, Products, []ResourceRelation{{"product_id", Products}}, "", []string{GetProductAttachments}},
		{productChangeLogs, Products, []ResourceRelation{{"product_id", Products}}, ListProductChangeLogs, nil},
	} {
		t.Run(test.resource.TableName(), func(t *testing.T) {
			spec, ok := ResourceByName(test.resource.Name)
			if !ok {
				t.Fatal("resource is not registered")
			}
			if spec.Resource != test.resource || spec.Parent != test.parent || spec.ListOperation != "" ||
				spec.Detail.Operation != test.list || !slices.Equal(spec.ChildOperations, test.childRoutes) {
				t.Fatalf("unexpected resource spec: %+v", spec)
			}
			if !slices.Equal(spec.Relations, test.relations) {
				t.Fatalf("relations = %+v, want %+v", spec.Relations, test.relations)
			}
		})
	}
	for _, test := range []struct {
		resource Resource
		parent   string
	}{
		{productVariants, "product_id"},
		{productVariantCosts, "product_variant_id"},
		{productCosts, "product_id"},
		{productTags, "product_id"},
		{productKitItems, "parent_product_id"},
		{productManufacturing, "parent_product_id"},
		{productAttachments, "product_id"},
		{productChangeLogs, "product_id"},
	} {
		spec, ok := ResourceByName(test.resource.Name)
		if !ok {
			t.Fatalf("%s is not registered", test.resource.Name)
		}
		if column, ok := spec.ParentColumn(); !ok || column != test.parent {
			t.Fatalf("%s parent column = %q, %t, want %q", test.resource.Name, column, ok, test.parent)
		}
	}
	products, ok := ResourceByName(Products.Name)
	if !ok || products.Detail.Store == nil || products.Detail.Related == nil || products.Detail.StoreRelated == nil {
		t.Fatalf("unexpected product detail: %+v", products.Detail)
	}
	if want := []string{productCosts.Name, productChangeLogs.Name}; !slices.Equal(products.Detail.Children, want) {
		t.Fatalf("product children = %v, want %v", products.Detail.Children, want)
	}
}

// A child row arrives from a route that names the parent, so the route path
// gives the table name: the parent path is the scope and the last segment is the
// field.
func TestParityGroupETableNames(t *testing.T) {
	for _, spec := range parityGroupE() {
		for _, id := range append(slices.Clone(spec.ChildOperations), spec.Detail.Operation) {
			if id == "" {
				continue
			}
			op, ok := catalog.ByID(id)
			if !ok || op.Method != http.MethodGet {
				t.Fatalf("%s is not a catalog GET", id)
			}
			scope, field := childTableSource(op.Path)
			table, ok := vocabulary.English(vocabulary.Table, scope, field)
			if !ok || table != spec.TableName() {
				t.Fatalf("%s names table %q, want %q", id, table, spec.TableName())
			}
		}
	}
}

// The variant costs route needs the product and one variant, so it is a related
// read of the product detail: one read for each variant the detail carries.
func TestProductRelatedReads(t *testing.T) {
	reads, err := productRelatedReads(800, []byte(`{"id":800,"variacoes":[{"id":9001},{"id":9002}]}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []RelatedRead{
		{Resource: productVariantCosts.Name, Operation: ListProductVariantCosts, PathIDs: map[string]int64{"idProduto": 800, "idVariacao": 9001}},
		{Resource: productVariantCosts.Name, Operation: ListProductVariantCosts, PathIDs: map[string]int64{"idProduto": 800, "idVariacao": 9002}},
	}
	if !reflect.DeepEqual(reads, want) {
		t.Fatalf("reads = %+v, want %+v", reads, want)
	}
	for _, body := range []string{`{"id":800}`, `{"id":800,"variacoes":[]}`, `{"id":800,"variacoes":null}`} {
		if reads, err := productRelatedReads(800, []byte(body)); err != nil || len(reads) != 0 {
			t.Errorf("%s: reads %+v, error %v", body, reads, err)
		}
	}
	for _, body := range []string{`null`, `{"variacoes":{}}`, `{"variacoes":[{"id":0}]}`, `{"variacoes":[{"sku":"A"}]}`} {
		if _, err := productRelatedReads(800, []byte(body)); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestDecodeChildPage(t *testing.T) {
	page, err := DecodeChildPage([]byte(`{"itens":[{"id":1},{"id":2}],"paginacao":{"limit":2,"offset":0,"total":2}}`), 2, 0)
	if err != nil || len(page.Items) != 2 || page.Page.Total != 2 {
		t.Fatalf("standard page: %+v, %v", page, err)
	}
	// The whole collection that the sync assembled proves its total.
	page, err = DecodeChildPage([]byte(`{"itens":[{"id":3}],"paginacao":{"limit":1,"offset":0,"total":1}}`), 0, 0)
	if err != nil || len(page.Items) != 1 || page.Page.Total != 1 {
		t.Fatalf("whole collection: %+v, %v", page, err)
	}
	// A route that the contract reads with pagination must answer a page. A bare
	// array, or a body that hides a partial answer behind another key, is a
	// failure: only a route documented without pagination answers an array, and
	// its store decodes it as one collection.
	for _, invalid := range []string{
		`null`, `{}`, `{"itens":null}`, `{"itens":[{"id":1}]}`, `{"itens":[{"id":1}],"total":200}`,
		`[{"id":3}]`, `[{"id":1},{"id":1}]`, `[{"id":0}]`,
		`{"itens":[{"id":1},{"id":1}],"paginacao":{"limit":2,"offset":0,"total":2}}`,
	} {
		if _, err := DecodeChildPage([]byte(invalid), 100, 0); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	if _, err := DecodeChildPage([]byte(`[{"id":1}]`), 100, 100); err == nil {
		t.Error("accepted a bare array at a nonzero offset")
	}
	if _, err := DecodeChildPage([]byte(`{"itens":[{"id":1}],"paginacao":{"limit":1,"offset":0,"total":2}}`), 0, 0); err == nil {
		t.Error("accepted a whole collection whose total does not match its rows")
	}
}

func childTableSource(path string) (string, string) {
	segments := strings.Split(strings.TrimPrefix(path, "/"), "/")
	var kept []string
	for _, segment := range segments {
		if !strings.HasPrefix(segment, "{") {
			kept = append(kept, segment)
		}
	}
	if len(kept) < 2 {
		return "", ""
	}
	return strings.Join(kept[:len(kept)-1], "/"), kept[len(kept)-1]
}
