package query

import (
	"maps"
	"slices"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

type schema map[string]any

// ReadSchema returns the typed tool schema for the given grants. Relations
// require a common account with access to every module along their path.
func (r *TypedReader) ReadSchema(credential *policy.Credential) map[string]any {
	if credential == nil || credential.ID == "" {
		return nil
	}
	var roots []schema
	for index, entity := range r.model.entities {
		if entity.demand.operation == "" && entity.listOperation == "" {
			continue
		}
		accounts := filterSchemaAccounts(credential.Accounts, entity.module)
		if len(accounts) == 0 {
			continue
		}
		root := r.model.selectorSchema(index, accounts, 1)
		props := root["properties"].(schema)
		props["entity"] = enumSchema([]string{entity.name})
		props["accounts"] = arraySchema(enumSchema(slices.Sorted(maps.Keys(accounts))), runtimeReadLimits.Accounts)
		if entity.demand.operation != "" {
			props["id"] = schema{"type": "integer", "minimum": 1, "description": "Read one ID. Select one account."}
		}
		if entity.listOperation != "" {
			props["cursor"] = schema{"type": "string", "maxLength": 2048, "description": "Resume the same query using the returned cursor."}
			props["offset"] = schema{"type": "integer", "minimum": 0, "maximum": runtimeReadLimits.Offset}
			props["count"] = schema{"type": "boolean"}
			var groupFields []string
			for _, f := range entity.fields {
				if f.documentPath == "" {
					groupFields = append(groupFields, f.name)
				}
			}
			props["group_by"] = arraySchema(enumSchema(groupFields), len(groupFields))
			var measures []string
			for _, f := range entity.fields {
				if f.kind == decimal {
					measures = append(measures, f.name)
				}
			}
			if len(measures) > 0 {
				props["sum"] = arraySchema(enumSchema(measures), len(measures))
			}
		}
		root["required"] = []string{"entity"}
		roots = append(roots, root)
	}
	if len(roots) == 0 {
		return nil
	}
	return schema{"type": "object", "oneOf": roots}
}

func filterSchemaAccounts(accounts map[string]map[catalog.Scope]policy.Grant, module string) map[string]map[catalog.Scope]policy.Grant {
	out := make(map[string]map[catalog.Scope]policy.Grant)
	for slug, scopes := range accounts {
		if hasModule(scopes, module) {
			out[slug] = scopes
		}
	}
	return out
}

func (m readModel) selectorSchema(index int, accounts map[string]map[catalog.Scope]policy.Grant, depth int) schema {
	entity := m.entities[index]
	fields := make([]string, 0, len(entity.fields))
	var predicates []schema
	for _, field := range entity.fields {
		fields = append(fields, field.name)
		if field.documentPath != "" {
			continue
		}
		values := schema{"type": "string", "maxLength": 256}
		switch {
		case field.enumScope != "":
			var choices []string
			for _, v := range field.enumValues {
				choices = append(choices, v.slug)
			}
			values = enumSchema(choices)
		case field.kind == integer:
			values = schema{"type": "integer"}
		case field.kind == decimal:
			values["pattern"] = `^-?[0-9]+(\.[0-9]+)?$`
		}
		operators := []string{"eq", "in"}
		if field.rangeKey != "" {
			operators = append(operators, "gte", "lte")
		}
		for i, op := range operators {
			operators[i], _ = vocabulary.English(vocabulary.Filter, "", op)
		}
		predicates = append(predicates, objectSchema(schema{
			"field": enumSchema([]string{field.name}), "operator": enumSchema(operators),
			"values": arraySchema(values, runtimeReadLimits.InValues),
		}, "field", "operator", "values"))
	}
	props := schema{
		"fields": arraySchema(enumSchema(fields), len(fields)),
		"where":  arraySchema(schema{"oneOf": predicates}, runtimeReadLimits.Nodes),
		"limit":  schema{"type": "integer", "minimum": 1, "maximum": runtimeReadLimits.SelectorRows},
	}
	if depth < maxReadDepth {
		var children []schema
		for _, edge := range m.relations {
			if edge.from != index {
				continue
			}
			allowed := filterSchemaAccounts(accounts, edge.module)
			if len(allowed) == 0 {
				continue
			}
			child := m.selectorSchema(edge.to, allowed, depth+1)
			child["required"] = []string{"relation", "fields"}
			childProps := child["properties"].(schema)
			childProps["relation"] = enumSchema([]string{edge.name})
			childProps["match"] = schema{"type": "boolean", "description": "Require at least one matching related row."}
			children = append(children, child)
		}
		if len(children) != 0 {
			props["include"] = arraySchema(schema{"oneOf": children}, len(children))
		}
	}
	return objectSchema(props)
}

func objectSchema(properties schema, required ...string) schema {
	result := schema{"type": "object", "additionalProperties": false, "properties": properties}
	if len(required) > 0 {
		result["required"] = required
	}
	return result
}

func enumSchema(values []string) schema { return schema{"type": "string", "enum": values} }

func arraySchema(items schema, maxItems int) schema {
	return schema{"type": "array", "items": items, "maxItems": maxItems}
}
