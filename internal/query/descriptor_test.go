package query

import (
	"strings"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog/naming"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// Compiler unit tests use a small column fixture. The MCP parity test uses the
// current migrations and covers the full registry.
func testReadModel() (readModel, error) {
	specs := replica.Registry()
	columns := make(map[string][]replica.ReadColumn)
	for _, spec := range specs {
		columns[spec.TableName()] = []replica.ReadColumn{{Name: "olist_id", Type: "bigint", Index: "fixture_index"}, {Name: "deleted_at", Type: "timestamp with time zone"}, {Name: "detail_loaded", Type: "boolean"}}
	}
	columns["orders"] = append(columns["orders"],
		replica.ReadColumn{Name: "order_number", Type: "bigint", Index: "fixture_index"},
		replica.ReadColumn{Name: "status", Type: "bigint", Index: "fixture_index"},
		replica.ReadColumn{Name: "total_value", Type: "numeric"},
		replica.ReadColumn{Name: "created_at", Type: "date", Index: "fixture_index"},
	)
	columns["contacts"] = append(columns["contacts"],
		replica.ReadColumn{Name: "name", Type: "text"},
		replica.ReadColumn{Name: "tax_id", Type: "text", Index: "fixture_index"},
	)
	columns["order_items"] = []replica.ReadColumn{{Name: "ordinal", Type: "integer"}, {Name: "quantity", Type: "numeric"}}
	columns["products"] = append(columns["products"], replica.ReadColumn{Name: "name", Type: "text", Index: "fixture_index"})
	columns["purchase_orders"] = append(columns["purchase_orders"],
		replica.ReadColumn{Name: "status", Type: "text", Index: "fixture_index"},
		replica.ReadColumn{Name: "number", Type: "text", Index: "fixture_index"},
	)
	columns["purchase_order_items"] = []replica.ReadColumn{{Name: "ordinal", Type: "integer"}, {Name: "quantity", Type: "numeric"}, {Name: "unit_price", Type: "numeric"}}
	columns["receivables"] = append(columns["receivables"], replica.ReadColumn{Name: "balance", Type: "numeric", Index: "fixture_index"})
	columns["stock_items"] = append(columns["stock_items"],
		replica.ReadColumn{Name: "name", Type: "text", Index: "fixture_index"},
		replica.ReadColumn{Name: "balance", Type: "numeric", Index: "fixture_index"},
		replica.ReadColumn{Name: "available", Type: "numeric"},
	)
	columns["stock_item_deposits"] = append(columns["stock_item_deposits"], replica.ReadColumn{Name: "balance", Type: "numeric"})
	columns["stock_movement_logs"] = append(columns["stock_movement_logs"],
		replica.ReadColumn{Name: "type", Type: "text", Index: "fixture_index"},
		replica.ReadColumn{Name: "quantity", Type: "numeric"},
		replica.ReadColumn{Name: "origin_type", Type: "text"},
	)
	columns["service_orders"] = append(columns["service_orders"], replica.ReadColumn{Name: "equipment", Type: "text"})
	return buildReadModel(specs, columns)
}

func TestReadModel(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	wants := map[string]string{
		"orders": "idPedido", "contacts": "idContato", "products": "idProduto", "order_items": "", "invoices": "idNota",
		"crm_stages": "idEstagio", "crm_subjects": "idAssunto", "contact_types": "",
		"purchase_orders": "idOrdemCompra",
	}
	for _, entity := range model.entities {
		if !naming.Slug(entity.name) {
			t.Errorf("invalid entity name %q", entity.name)
		}
		if want, ok := wants[entity.name]; ok {
			if entity.demand.pathParameter != want {
				t.Errorf("%s maps record identity to %q, want %q", entity.name, entity.demand.pathParameter, want)
			}
			delete(wants, entity.name)
		}
	}
	if len(wants) != 0 {
		t.Errorf("missing entities %v", wants)
	}
	checks, err := model.relationRequirements(queryTestTable)
	if err != nil {
		t.Fatal(err)
	}
	joins := make(map[[3]string]bool)
	for _, relation := range checks {
		joins[[3]string{relation.SourceTable, relation.SourceColumn, relation.TargetTable}] = true
	}
	for _, spec := range replica.Registry() {
		for _, ref := range spec.Relations {
			key := [3]string{spec.TableName(), ref.Column, ref.Target.TableName()}
			if !joins[key] {
				t.Errorf("missing relation %v", key)
			}
			delete(joins, key)
		}
	}
	if len(joins) != 0 {
		t.Errorf("relations absent from registry: %v", joins)
	}
}

func TestReadReferenceObservations(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	want := map[[2]string]observation{
		{"orders", "customer_id"}:        listKeyObservation,
		{"orders", "deposit_id"}:         detailObservation,
		{"service_orders", "contact_id"}: listKeyObservation,
		{"service_orders", "deposit_id"}: detailObservation,
		{"order_items", "product_id"}:    eitherObservation,
	}
	for _, edge := range model.relations {
		if edge.collection {
			continue
		}
		key := [2]string{model.entities[edge.from].name, edge.foreignKey}
		if observation, ok := want[key]; ok {
			if edge.fkObservation != observation {
				t.Errorf("reference %v uses %d, want %d", key, edge.fkObservation, observation)
			}
			delete(want, key)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing references %v", want)
	}
}

func TestReadModelRejectsPayloadPaths(t *testing.T) {
	for _, path := range []string{"raw", "detail", "list_item", "raw->>'name'", `raw #>> '{customer,id}'`} {
		t.Run(path, func(t *testing.T) {
			model, err := testReadModel()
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

func TestReferenceObservationsAndRequirements(t *testing.T) {
	model, err := testReadModel()
	if err != nil {
		t.Fatal(err)
	}
	for _, edge := range model.relations {
		if edge.collection {
			continue
		}
		entity := model.entities[edge.from]
		field, ok := queryField(entity, edge.name+"_id")
		if !ok || field.reference == nil || field.observed != edge.fkObservation || field.reference.target != model.entities[edge.to].name {
			t.Fatalf("bad field for %s.%s: %+v", entity.name, edge.name, field)
		}
	}
	checks, err := model.relationRequirements(queryTestTable)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range checks {
		for _, entity := range model.entities {
			if entity.name != check.TargetTable {
				continue
			}
			for _, field := range entity.fields {
				if field.reference != nil {
					if _, ok := check.TargetFields[field.column]; ok {
						t.Fatalf("synthetic foreign key checked as target payload: %s.%s", entity.name, field.column)
					}
				}
			}
		}
	}
}

func TestReferenceFieldCollisions(t *testing.T) {
	for _, existing := range []fieldDescriptor{
		{name: "customer_id", column: "other", kind: integer},
		{name: "other", column: "customer_id", kind: integer},
		{name: "customer_id", column: "other_id", reference: &referenceField{target: "contacts", foreignKey: "other_id"}},
	} {
		model := readModel{entities: []entityDescriptor{{name: "orders", fields: []fieldDescriptor{existing}}, {name: "contacts"}}}
		if err := model.addReferenceField(relationDescriptor{from: 0, to: 1, name: "customer", foreignKey: "customer_id"}); err == nil {
			t.Fatalf("accepted collision with %+v", existing)
		}
	}
}
