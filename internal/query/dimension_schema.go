package query

import (
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

type describedDimension struct {
	name         string
	field, label fieldDescriptor
	businessKey  string
}

func (m readModel) describeDimensions(index int, accounts map[string]map[catalog.Scope]policy.Grant, depth int) []describedDimension {
	var out []describedDimension
	var visit func(int, string, map[string]map[catalog.Scope]policy.Grant, int)
	visit = func(index int, prefix string, accounts map[string]map[catalog.Scope]policy.Grant, depth int) {
		entity := m.entities[index]
		if prefix != "" {
			add := func(name string) {
				field, label := entity.dimensionField(name)
				if field.name == "" {
					return
				}
				var key string
				if field.positiveID && entity.businessKey() != "" {
					key = prefix + entity.businessKey()
				}
				out = append(out, describedDimension{prefix + name, field, label, key})
			}
			for _, field := range entity.fields {
				add(field.name)
			}
			if entity.name == "sellers" {
				add("tax_id")
			}
		}
		if depth < maxReadDepth {
			for _, edge := range m.relations {
				if edge.from != index || !m.dimensionEdge(edge) {
					continue
				}
				if allowed := filterSchemaAccounts(accounts, edge.module); len(allowed) != 0 {
					visit(edge.to, prefix+edge.name+".", allowed, depth+1)
					if alias := m.categoryPath(edge); alias != "" && alias != edge.name {
						visit(edge.to, prefix+alias+".", allowed, depth+1)
					}
				}
			}
		}
	}
	visit(index, "", accounts, depth)
	return out
}

// The metadata is shared by schema discovery and the compact description.
func addDimensions(selector schema, entity entityDescriptor, dimensions []describedDimension) {
	if len(dimensions) == 0 {
		return
	}
	metadata := make(schema, len(dimensions))
	props := selector["properties"].(schema)
	var predicates []schema
	for _, field := range entity.fields {
		if filterField(field) {
			predicates = append(predicates, fieldPredicateSchema(field.name, field))
		}
	}
	for _, d := range dimensions {
		entry := schema{"group": groupField(d.field), "values": fieldValueSchema(d.field)}
		if d.label.name != "" {
			entry["label"] = d.label.name
		}
		if d.field.positiveID {
			entry["single_account"] = true
		}
		if d.businessKey != "" {
			entry["business_key"] = d.businessKey
		}
		if filterField(d.field) {
			entry["operators"] = filterOperatorChoices(d.field)
			predicates = append(predicates, fieldPredicateSchema(d.name, d.field))
		}
		if dateOrderField(d.field) {
			entry["periods"] = groupPeriods
		}
		metadata[d.name] = entry
	}
	selector["x-dimensions"] = metadata
	if len(predicates) != 0 {
		props["where"] = predicateArray(schema{"oneOf": predicates})
	}
}
