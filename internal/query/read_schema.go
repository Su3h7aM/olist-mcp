package query

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

type schema map[string]any

// ReadSchema returns the common read arguments and the granted root entities.
func (r *TypedReader) ReadSchema(credential *policy.Credential) map[string]any {
	var entities []string
	for index := range r.model.entities {
		if r.rootAccounts(credential, index) != nil {
			entities = append(entities, r.model.entities[index].name)
		}
	}
	if len(entities) == 0 {
		return nil
	}
	stringChoices := arraySchema(schema{"type": "string"}, runtimeReadLimits.Nodes)
	selection := selectorProperties()
	selection["fields"] = stringChoices
	selection["where"] = predicateArray(predicateSchema(
		schema{"type": "string"}, operatorNames(predicateOperators[:]), schema{"type": []string{"string", "integer", "boolean"}},
	))
	selection["include"] = arraySchema(schemaRef("include"), runtimeReadLimits.Nodes)
	root := maps.Clone(selection)
	addRootProperties(root, enumSchema(entities), schema{"type": "string"}, true, true)
	root["group_by"] = stringChoices
	root["sum"] = stringChoices
	addRelationProperties(selection, schema{"type": "string"})
	result := objectSchema(root, "entity")
	result["$defs"] = schema{"include": objectSchema(selection, "relation", "fields")}
	return result
}

// DescribeRead returns the typed schema for one granted root, including its
// relations. A relation path requires one common account with all its grants.
func (r *TypedReader) DescribeRead(credential *policy.Credential, name string) map[string]any {
	index := slices.IndexFunc(r.model.entities, func(e entityDescriptor) bool { return e.name == name })
	if index < 0 {
		return nil
	}
	accounts := r.rootAccounts(credential, index)
	if accounts == nil {
		return nil
	}
	entity := r.model.entities[index]
	b := discovery{model: r.model, definitions: make(schema), selectors: make(map[selectorKey]string), shapes: make(map[string]string)}
	root := b.selector(index, accounts, 1)
	props := root["properties"].(schema)
	addRootProperties(props, enumSchema([]string{name}), enumSchema(slices.Sorted(maps.Keys(accounts))), entity.demand.operation != "", entity.listOperation != "")
	if entity.listOperation != "" {
		groupFields := fieldChoices(entity, groupField)
		props["group_by"] = arraySchema(enumSchema(groupFields), len(groupFields))
		measures := fieldChoices(entity, sumField)
		if len(measures) > 0 {
			props["sum"] = arraySchema(enumSchema(measures), len(measures))
		}
	}
	root["required"] = []string{"entity"}
	root["$defs"] = b.definitions
	return root
}

func (r *TypedReader) rootAccounts(credential *policy.Credential, index int) map[string]map[catalog.Scope]policy.Grant {
	entity := r.model.entities[index]
	if credential == nil || credential.ID == "" || entity.demand.operation == "" && entity.listOperation == "" {
		return nil
	}
	accounts := filterSchemaAccounts(credential.Accounts, entity.module)
	if len(accounts) == 0 {
		return nil
	}
	return accounts
}

func addRootProperties(props, entity, account schema, knownID, list bool) {
	props["entity"] = entity
	props["accounts"] = arraySchema(account, runtimeReadLimits.Accounts)
	if knownID {
		props["id"] = schema{"type": "integer", "minimum": 1, "description": "Read one ID. Select one account."}
	}
	if list {
		props["cursor"] = schema{"type": "string", "maxLength": 2048, "description": "Resume the same query using the returned cursor."}
		props["offset"] = schema{"type": "integer", "minimum": 0, "maximum": runtimeReadLimits.Offset}
		props["count"] = schema{"type": "boolean"}
	}
}

func selectorProperties() schema {
	return schema{"limit": schema{"type": "integer", "minimum": 1, "maximum": runtimeReadLimits.SelectorRows}}
}

func addRelationProperties(props, relation schema) {
	props["relation"] = relation
	props["match"] = schema{"type": "boolean", "description": "Require at least one matching related row."}
}

func predicateArray(items schema) schema { return arraySchema(items, runtimeReadLimits.Nodes) }

func predicateSchema(field schema, operators []string, values schema) schema {
	return objectSchema(schema{
		"field":    field,
		"operator": enumSchema(operators),
		"values":   arraySchema(values, runtimeReadLimits.InValues),
	}, "field", "operator", "values")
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
	shapes      map[string]string
}

type selectorKey struct {
	entity, depth      int
	accounts, relation string
}

func (b *discovery) selector(index int, accounts map[string]map[catalog.Scope]policy.Grant, depth int) schema {
	entity := b.model.entities[index]
	props := selectorProperties()
	b.addFieldProperties(props, entity)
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
func (b *discovery) addFieldProperties(props schema, entity entityDescriptor) {
	fieldsKey, whereKey := entity.name+"_fields", entity.name+"_where"
	if _, ok := b.definitions[fieldsKey]; !ok {
		fields := make([]string, 0, len(entity.fields))
		var predicates []schema
		var enumDescriptions []string
		for _, field := range entity.fields {
			fields = append(fields, field.name)
			choices := enumChoices(field)
			if len(choices) != 0 {
				enumDescriptions = append(enumDescriptions, field.name+" values are "+strings.Join(choices, ", ")+".")
			}
			if !filterField(field) {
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
			predicates = append(predicates, predicateSchema(enumSchema([]string{field.name}), filterOperatorChoices(field), values))
		}
		choices := arraySchema(enumSchema(fields), len(fields))
		if len(enumDescriptions) != 0 {
			choices["description"] = strings.Join(enumDescriptions, " ")
		}
		if shared := b.define(fieldsKey, choices); shared != fieldsKey {
			// Keep the entity-specific field key available for discovery.
			b.definitions[fieldsKey] = schemaRef(shared)
		}
		if len(predicates) != 0 {
			if shared := b.define(whereKey, predicateArray(schema{"oneOf": predicates})); shared != whereKey {
				b.definitions[whereKey] = schemaRef(shared)
			}
		}
	}
	props["fields"] = schemaRef(fieldsKey)
	if _, ok := b.definitions[whereKey]; ok {
		props["where"] = schemaRef(whereKey)
	}
}

func (b *discovery) relation(edge relationDescriptor, accounts map[string]map[catalog.Scope]policy.Grant, depth int) schema {
	key := selectorKey{edge.to, depth, strings.Join(slices.Sorted(maps.Keys(accounts)), ","), edge.name}
	name, ok := b.selectors[key]
	if !ok {
		child := b.selector(edge.to, accounts, depth)
		child["required"] = []string{"relation", "fields"}
		props := child["properties"].(schema)
		addRelationProperties(props, enumSchema([]string{edge.name}))
		// Child definitions already share references, so identical shapes
		// compare equal even when their grants or remaining depth differ.
		name = b.define("include_"+edge.name+"_"+strconv.Itoa(len(b.shapes)), child)
		b.selectors[key] = name
	}
	return schemaRef(name)
}

func (b *discovery) define(name string, value schema) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	shape := string(encoded)
	if shared, ok := b.shapes[shape]; ok {
		return shared
	}
	b.shapes[shape] = name
	b.definitions[name] = value
	return name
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
