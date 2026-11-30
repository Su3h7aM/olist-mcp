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
				if field.positiveID {
					key = entity.businessKey()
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

// ReadDimension describes how a relation path identifies a group.
type ReadDimension struct {
	Type          string `json:"type"`
	Label         string `json:"label,omitempty"`
	BusinessKey   string `json:"business_key,omitempty"`
	SingleAccount bool   `json:"single_account,omitempty"`
}

func dimensionMetadata(dimensions []describedDimension) map[string]ReadDimension {
	result := make(map[string]ReadDimension, len(dimensions))
	for _, d := range dimensions {
		result[d.name] = ReadDimension{readFieldType(d.field), d.label.name, d.businessKey, d.field.positiveID && !filterField(d.field)}
	}
	return result
}
