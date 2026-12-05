package replica

import (
	"bytes"
	"testing"
)

func TestDecodeCategoryTree(t *testing.T) {
	body := []byte(`{"id":1,"descricao":"Root","filhas":[{"id":2,"descricao":"Child","filhas":[{"id":3,"descricao":"Grandchild","filhas":[]}]},{"id":4,"descricao":"Sibling"}]}`)
	page, err := DecodeCategoryTree(body, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Page.Limit != 100 || page.Page.Offset != 0 || page.Page.Total != 4 || len(page.Items) != 1 {
		t.Fatalf("unexpected page: %+v", page)
	}
	if !bytes.Equal(page.Items[0], body) {
		t.Fatalf("tree body changed: %s", page.Items[0])
	}
	if _, err := DecodeCategoryTree([]byte(`{"id":1,"descricao":"Root"}`), 100, 0); err != nil {
		t.Fatalf("tree without children: %v", err)
	}
	if _, err := DecodeCategoryTree([]byte(`{"id":1,"descricao":"Root","filhas":null}`), 100, 0); err != nil {
		t.Fatalf("tree with null children: %v", err)
	}
	for _, test := range []struct {
		body  string
		roots int
		total int64
	}{
		{`[]`, 0, 0},
		{`[{"id":1,"filhas":[{"id":2}]},{"id":3}]`, 2, 3},
	} {
		page, err := DecodeCategoryTree([]byte(test.body), 100, 0)
		if err != nil || len(page.Items) != test.roots || page.Page.Total != test.total {
			t.Errorf("forest has %d roots and %d nodes: %v", len(page.Items), page.Page.Total, err)
		}
	}

}

func TestDecodeCategoryTreeRejectsInvalidShapes(t *testing.T) {
	for _, body := range []string{
		`null`,
		`[null]`,
		`[{"id":1},{"id":1}]`,
		`{}`,
		`{"id":0,"descricao":"Root"}`,
		`{"id":1,"descricao":"Root","filhas":{}}`,
		`{"id":1,"descricao":"Root","filhas":[{"id":1,"descricao":"Duplicate"}]}`,
		`{"id":1,"descricao":"Root","filhas":[{"id":2,"descricao":"Child","filhas":[{"id":0}]}]}`,
	} {
		if _, err := DecodeCategoryTree([]byte(body), 100, 0); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	if _, err := DecodeCategoryTree([]byte(`{"id":1,"descricao":"Root"}`), 100, 1); err == nil {
		t.Error("accepted a nonzero tree offset")
	}
}

func TestParityGroupBRegistry(t *testing.T) {
	for _, test := range []struct {
		resource    Resource
		list        string
		detail      string
		unpaginated bool
		relations   []ResourceRelation
	}{
		{Brands, ListBrands, "", false, nil},
		{ProductCategories, ListCategoryTree, GetCategory, true, []ResourceRelation{{"product_category_id", ProductCategories}}},
		{TagGroups, ListTagGroups, "", false, nil},
		{Tags, ListTags, "", false, []ResourceRelation{{"tag_group_id", TagGroups}}},
	} {
		t.Run(test.resource.TableName(), func(t *testing.T) {
			spec, ok := ResourceByName(test.resource.Name)
			if !ok {
				t.Fatal("resource is not registered")
			}
			if spec.Resource != test.resource || spec.ListOperation != test.list || spec.Detail.Operation != test.detail || spec.Unpaginated != test.unpaginated || !spec.Reference {
				t.Fatalf("unexpected resource spec: %+v", spec)
			}
			if len(spec.Relations) != len(test.relations) {
				t.Fatalf("relations = %+v, want %+v", spec.Relations, test.relations)
			}
			for i, relation := range test.relations {
				if spec.Relations[i] != relation {
					t.Fatalf("relation %d = %+v, want %+v", i, spec.Relations[i], relation)
				}
			}
		})
	}
	products, ok := ResourceByName(Products.Name)
	if !ok || len(products.Relations) != 3 || products.Relations[0] != (ResourceRelation{"brand_id", Brands}) || products.Relations[1] != (ResourceRelation{"product_category_id", ProductCategories}) || products.Relations[2] != (ResourceRelation{"parent_product_id", Products}) {
		t.Fatalf("unexpected product relations: %+v", products.Relations)
	}
}
