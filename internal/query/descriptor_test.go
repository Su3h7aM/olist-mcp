package query

import (
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

func TestReadModel(t *testing.T) {
	model, err := buildReadModel()
	if err != nil {
		t.Fatal(err)
	}
	wants := map[string]string{"orders": "idPedido", "contacts": "idContato", "products": "idProduto", "orders/items": ""}
	if len(model.entities) != len(wants) {
		t.Fatalf("got %d entities, want %d", len(model.entities), len(wants))
	}
	enumScopes := make(map[string]bool)
	for _, item := range vocabulary.Inventory() {
		if item.Kind == vocabulary.Enum {
			if _, ok := vocabulary.English(item.Kind, item.Scope, item.Olist); ok {
				enumScopes[item.Scope] = true
			}
		}
	}
	for _, entity := range model.entities {
		if want, ok := wants[entity.name]; !ok || entity.demand.pathParameter != want {
			t.Errorf("%s maps record identity to %q, want %q", entity.name, entity.demand.pathParameter, want)
		}
		for _, field := range entity.fields {
			if field.enumScope != "" && !enumScopes[field.enumScope] {
				t.Errorf("%s.%s has no reviewed values in %s", entity.name, field.name, field.enumScope)
			}
		}
	}
	tables := map[string]string{"orders": "orders", "contacts": "contacts", "products": "products", "orders/items": "order_items"}
	checks, err := model.relationRequirements(func(entity string) (string, bool) {
		table, exists := tables[entity]
		return table, exists
	})
	if err != nil {
		t.Fatal(err)
	}
	joins := map[[3]string]bool{
		{"orders", "customer_id", "contacts"}:     true,
		{"order_items", "order_id", "orders"}:     true,
		{"order_items", "product_id", "products"}: true,
	}
	for _, relation := range checks {
		key := [3]string{relation.SourceTable, relation.SourceColumn, relation.TargetTable}
		if !joins[key] {
			t.Errorf("unexpected relation %v", key)
		}
		delete(joins, key)
	}
	if len(joins) != 0 {
		t.Errorf("missing relations %v", joins)
	}
}

func TestReadModelRejectsPayloadPaths(t *testing.T) {
	for _, path := range []string{"raw", "detail", "list_item", "raw->>'name'", `raw #>> '{customer,id}'`} {
		t.Run(path, func(t *testing.T) {
			model, err := buildReadModel()
			if err != nil {
				t.Fatal(err)
			}
			field := &model.entities[0].fields[0]
			column := field.column
			field.column, field.rangeKey, field.indexKey = path, path, path
			if err := model.validate(); err == nil || !strings.Contains(err.Error(), "invalid field descriptor") {
				t.Fatalf("payload field accepted: %v", err)
			}
			field.column, field.rangeKey, field.indexKey = column, column, column
			model.relations[0].foreignKey = path
			if err := model.validate(); err == nil || !strings.Contains(err.Error(), "invalid relation descriptor") {
				t.Fatalf("payload join accepted: %v", err)
			}
		})
	}
}
