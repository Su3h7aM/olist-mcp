package query

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
)

type schema map[string]any

// ReadEntities returns the root entities available to the credential.
func (r *TypedReader) ReadEntities(credential *policy.Credential) []string {
	var entities []string
	for index := range r.model.entities {
		if r.rootAccounts(credential, index) != nil {
			entities = append(entities, r.model.entities[index].name)
		}
	}
	return entities
}

// ReadSchema returns the common read arguments and the granted root entities.
func (r *TypedReader) ReadSchema(credential *policy.Credential) map[string]any {
	entities := r.ReadEntities(credential)
	if len(entities) == 0 {
		return nil
	}
	stringChoices := arraySchema(schema{"type": "string"}, runtimeReadLimits.Nodes)
	selection := selectorProperties()
	selection["fields"] = arraySchema(schema{"type": "string"}, runtimeReadLimits.Nodes)
	selection["fields"].(schema)["description"] = fieldsDescription
	selection["where"] = predicateArray(predicateSchema(
		schema{"type": "string"}, operatorNames(predicateOperators[:]), schema{"type": []string{"string", "integer", "boolean"}},
	))
	selection["include"] = arraySchema(schemaRef("include"), runtimeReadLimits.Nodes)
	root := maps.Clone(selection)
	root["limit"] = maps.Clone(selection["limit"].(schema))
	addRootProperties(root, enumSchema(entities), schema{"type": "string"}, true, true)
	addGroupProperties(root, schema{"type": "string"}, schema{"type": "string"}, schema{"type": "string"}, schema{"type": "string"}, runtimeReadLimits.Nodes)
	root["sum"] = stringChoices
	addRelationProperties(selection, schema{"type": "string"})
	result := objectSchema(root, "entity")
	result["$defs"] = schema{"include": objectSchema(selection, "relation", "fields")}
	return result
}

// DescribeRead returns the typed schema for one granted root, including its
// relations. A relation path requires one common account with all its grants.
func (r *TypedReader) DescribeRead(credential *policy.Credential, name string, path ...string) map[string]any {
	index := slices.IndexFunc(r.model.entities, func(e entityDescriptor) bool { return e.name == name })
	if index < 0 {
		return nil
	}
	accounts := r.rootAccounts(credential, index)
	if accounts == nil {
		return nil
	}
	b := discovery{model: r.model, definitions: make(schema), selectors: make(map[selectorKey]string), shapes: make(map[string]string)}
	if len(path) != 0 {
		if len(path) >= maxReadDepth {
			return nil
		}
		var edge relationDescriptor
		for _, step := range path {
			match := slices.IndexFunc(r.model.relations, func(e relationDescriptor) bool { return e.from == index && e.name == step })
			if match == -1 {
				return nil
			}
			edge = r.model.relations[match]
			accounts = filterSchemaAccounts(accounts, edge.module)
			if len(accounts) == 0 {
				return nil
			}
			index = edge.to
		}
		selector := b.includeSelector(edge, accounts, len(path)+1)
		selector["$defs"] = b.definitions
		selector["x-relations"] = b.relationMap(index, accounts, len(path)+1)
		addDimensions(selector, r.model.entities[index], r.model.describeDimensions(index, accounts, len(path)+1))
		return selector
	}
	entity := r.model.entities[index]
	root := b.selector(index, accounts, 1)
	root["x-relations"] = b.relationMap(index, accounts, 1)
	dimensions := r.model.describeDimensions(index, accounts, 1)
	addDimensions(root, entity, dimensions)
	props := root["properties"].(schema)
	addRootProperties(props, enumSchema([]string{name}), enumSchema(slices.Sorted(maps.Keys(accounts))), entity.demand.operation != "", entity.listOperation != "")
	if entity.listOperation != "" {
		groupFields := fieldChoices(entity, groupField)
		dateFields := fieldChoices(entity, dateOrderField)
		periodFields := slices.Clone(dateFields)
		for _, d := range dimensions {
			if groupField(d.field) {
				groupFields = append(groupFields, d.name)
			}
			if dateOrderField(d.field) {
				periodFields = append(periodFields, d.name)
			}
		}
		var dates, periods, sums schema
		if len(periodFields) != 0 {
			periods = enumSchema(periodFields)
		}
		if len(dateFields) != 0 {
			dates = enumSchema(dateFields)
		}
		if measures := fieldChoices(entity, sumField); len(measures) != 0 {
			sums = enumSchema(measures)
			props["sum"] = arraySchema(sums, len(measures))
		}
		addGroupProperties(props, enumSchema(groupFields), dates, periods, sums, len(groupFields))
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
	accounts := arraySchema(account, runtimeReadLimits.Accounts)
	accounts["minItems"] = 1
	props["accounts"] = accounts
	limit := props["limit"].(schema)
	if list {
		limit["default"] = defaultReadLimit
		limit["maximum"] = maxGroupLimit
		limit["description"] = fmt.Sprintf("Default %d. Maximum %d for record lists, %d with count or sum, and 1 with id. has_more signals more rows or groups.", defaultReadLimit, runtimeReadLimits.SelectorRows, maxGroupLimit)
	} else {
		setSingleLimit(limit)
	}
	if knownID {
		props["id"] = schema{"type": "integer", "minimum": 1, "description": "Read one ID. Select one account."}
	}
	if list {
		props["cursor"] = schema{"type": "string", "maxLength": maxCursorLength, "description": "Resume the same record or group query when has_more is true. Omit offset when you use a cursor."}
		props["offset"] = schema{"type": "integer", "minimum": 0, "maximum": runtimeReadLimits.Offset}
		props["count"] = schema{"type": "boolean", "description": "Return a record count in each group."}
		props["total"] = schema{"type": "boolean", "description": "Count all matching records or groups before paging. Omit for a read with id."}
	}
}

func addGroupProperties(props, fields, dates, periods, sums schema, maximum int) {
	groups := fields
	desc := enumSchema([]string{"desc"})
	orders := []schema{objectSchema(schema{"metric": enumSchema([]string{"count"}), "direction": desc}, "metric", "direction")}
	if periods != nil {
		bucket := objectSchema(schema{"field": periods, "period": enumSchema(groupPeriods)}, "field", "period")
		bucket["description"] = "Bucket starts are calendar dates in America/Sao_Paulo. Weeks start on Monday."
		groups = schema{"oneOf": []schema{fields, bucket}}
	}
	if dates != nil {
		orders = append(orders, objectSchema(schema{"field": dates, "direction": enumSchema([]string{"asc", "desc"})}, "field", "direction"))
	}
	if sums != nil {
		orders = append(orders, objectSchema(schema{"metric": enumSchema([]string{"sum"}), "field": sums, "direction": desc}, "metric", "field", "direction"))
	}
	props["group_by"] = arraySchema(groups, maximum)
	order := arraySchema(schema{"oneOf": orders}, 1)
	order["description"] = "Sort a record list by an indexed date or a group page by a selected metric. Nulls sort last."
	props["order_by"] = order
}

func selectorProperties() schema {
	return schema{"limit": schema{"type": "integer", "minimum": 1, "maximum": runtimeReadLimits.SelectorRows}}
}

const fieldsDescription = "Required for record reads and includes. Omit on a root read with count or sum."

func setSingleLimit(limit schema) {
	limit["maximum"] = 1
	limit["default"] = 1
	limit["description"] = "Default 1 for a single record."
}

func addRelationProperties(props, relation schema) {
	props["relation"] = relation
	props["match"] = schema{"type": "boolean", "description": `Require at least one matching related row. For an order include with "relation":"items", set "match":true to return only orders with matching items.`}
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
		descriptions := []string{fieldsDescription}
		var detailFields []string
		for _, field := range entity.fields {
			fields = append(fields, field.name)
			if field.observed == detailObservation {
				detailFields = append(detailFields, field.name)
			}
			choices := enumChoices(field)
			if len(choices) != 0 {
				descriptions = append(descriptions, field.name+" values are "+strings.Join(choices, ", ")+".")
			}
			if !filterField(field) {
				continue
			}
			predicates = append(predicates, fieldPredicateSchema(field.name, field))
		}
		choices := arraySchema(enumSchema(fields), len(fields))
		if len(detailFields) != 0 {
			choices["x-detail-only"] = detailFields
			descriptions = append(descriptions, "Detail-only fields are "+strings.Join(detailFields, ", ")+".")
		}
		choices["description"] = strings.Join(descriptions, " ")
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

func fieldPredicateSchema(name string, field fieldDescriptor) schema {
	return predicateSchema(enumSchema([]string{name}), filterOperatorChoices(field), fieldValueSchema(field))
}

func fieldValueSchema(field fieldDescriptor) schema {
	choices := enumChoices(field)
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
	return values
}

func (b *discovery) relation(edge relationDescriptor, accounts map[string]map[catalog.Scope]policy.Grant, depth int) schema {
	key := selectorKey{edge.to, depth, strings.Join(slices.Sorted(maps.Keys(accounts)), ","), edge.name}
	name, ok := b.selectors[key]
	if !ok {
		child := b.includeSelector(edge, accounts, depth)
		// Child definitions already share references, so identical shapes
		// compare equal even when their grants or remaining depth differ.
		name = b.define("include_"+edge.name+"_"+strconv.Itoa(len(b.shapes)), child)
		b.selectors[key] = name
	}
	return schemaRef(name)
}

func (b *discovery) includeSelector(edge relationDescriptor, accounts map[string]map[catalog.Scope]policy.Grant, depth int) schema {
	child := b.selector(edge.to, accounts, depth)
	props := child["properties"].(schema)
	addRelationProperties(props, enumSchema([]string{edge.name}))
	required := []string{"relation", "fields"}
	limit := props["limit"].(schema)
	if edge.collection {
		required = append(required, "limit")
		limit["description"] = "Set a limit for each collection. has_more signals more related rows."
	} else {
		setSingleLimit(limit)
	}
	child["required"] = required
	return child
}

func (b *discovery) relationMap(index int, accounts map[string]map[catalog.Scope]policy.Grant, depth int) schema {
	result := make(schema)
	if depth < maxReadDepth {
		for _, edge := range b.model.relations {
			if edge.from != index || len(filterSchemaAccounts(accounts, edge.module)) == 0 {
				continue
			}
			entry := schema{"target": b.model.entities[edge.to].name, "cardinality": "one", "default_limit": 1}
			if edge.collection {
				entry["cardinality"], entry["default_limit"] = "many", nil
			}
			result[edge.name] = entry
		}
	}
	return result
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
