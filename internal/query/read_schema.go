package query

import (
	"maps"
	"slices"
	"strconv"
	"strings"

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
	b := discovery{model: r.model, definitions: make(schema), selectors: make(map[selectorKey]string)}
	for index, entity := range r.model.entities {
		if entity.demand.operation == "" && entity.listOperation == "" {
			continue
		}
		accounts := filterSchemaAccounts(credential.Accounts, entity.module)
		if len(accounts) == 0 {
			continue
		}
		root := b.selector(index, accounts, 1)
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
	result := schema{"type": "object", "oneOf": roots}
	if len(b.definitions) != 0 {
		result["$defs"] = b.definitions
	}
	return result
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

type discovery struct {
	model       readModel
	definitions schema
	selectors   map[selectorKey]string
}

type selectorKey struct {
	entity, depth      int
	accounts, relation string
}

func (b *discovery) selector(index int, accounts map[string]map[catalog.Scope]policy.Grant, depth int) schema {
	entity := b.model.entities[index]
	props := b.fieldProperties(entity)
	props["limit"] = schema{"type": "integer", "minimum": 1, "maximum": runtimeReadLimits.SelectorRows}
	if depth < maxReadDepth {
		var children []schema
		for _, edge := range b.model.relations {
			if edge.from != index {
				continue
			}
			allowed := filterSchemaAccounts(accounts, edge.module)
			if len(allowed) == 0 {
				continue
			}
			children = append(children, b.relation(edge, allowed, depth+1))
		}
		if len(children) != 0 {
			props["include"] = arraySchema(schema{"oneOf": children}, len(children))
		}
	}
	return objectSchema(props)
}

// Field choices and predicates only depend on the entity. Many permitted paths
// can reach the same entity, so keep one definition for each set of choices.
func (b *discovery) fieldProperties(entity entityDescriptor) schema {
	fieldsKey, whereKey := entity.name+"_fields", entity.name+"_where"
	if _, ok := b.definitions[fieldsKey]; !ok {
		fields := make([]string, 0, len(entity.fields))
		var predicates []schema
		var enumDescriptions []string
		for _, field := range entity.fields {
			fields = append(fields, field.name)
			choices := make([]string, 0, len(field.enumValues))
			for _, value := range field.enumValues {
				choices = append(choices, value.slug)
			}
			if len(choices) != 0 {
				enumDescriptions = append(enumDescriptions, field.name+" values are "+strings.Join(choices, ", ")+".")
			}
			if field.indexKey == "" {
				continue
			}
			values := schema{"type": "string", "maxLength": 256}
			switch {
			case len(choices) != 0:
				values = enumSchema(choices)
			case field.kind == integer:
				values = schema{"type": "integer"}
			case field.kind == boolType:
				values = schema{"type": "boolean"}
			case field.kind == date:
				values["format"] = "date"
			case field.kind == timestamp:
				values["format"] = "date-time"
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
		choices := arraySchema(enumSchema(fields), len(fields))
		if len(enumDescriptions) != 0 {
			choices["description"] = strings.Join(enumDescriptions, " ")
		}
		b.definitions[fieldsKey] = choices
		if len(predicates) != 0 {
			b.definitions[whereKey] = arraySchema(schema{"oneOf": predicates}, runtimeReadLimits.Nodes)
		}
	}
	props := schema{"fields": schemaRef(fieldsKey)}
	if _, ok := b.definitions[whereKey]; ok {
		props["where"] = schemaRef(whereKey)
	}
	return props
}

func (b *discovery) relation(edge relationDescriptor, accounts map[string]map[catalog.Scope]policy.Grant, depth int) schema {
	key := selectorKey{edge.to, depth, strings.Join(slices.Sorted(maps.Keys(accounts)), ","), edge.name}
	name, ok := b.selectors[key]
	if !ok {
		name = "include_" + edge.name + "_" + strconv.Itoa(len(b.selectors))
		b.selectors[key] = name
		child := b.selector(edge.to, accounts, depth)
		child["required"] = []string{"relation", "fields"}
		props := child["properties"].(schema)
		props["relation"] = enumSchema([]string{edge.name})
		props["match"] = schema{"type": "boolean", "description": "Require at least one matching related row."}
		b.definitions[name] = child
	}
	return schemaRef(name)
}

func schemaRef(name string) schema { return schema{"$ref": "#/$defs/" + name} }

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
