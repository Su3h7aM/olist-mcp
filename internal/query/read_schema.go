package query

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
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
	root := compactSelection()
	addRootProperties(root, enumSchema(entities), schema{"type": "string"}, true, true)
	addGroupProperties(root, schema{"type": "string"}, schema{"type": "string"}, schema{"type": "string"}, schema{"type": "string"}, runtimeReadLimits.Nodes)
	root["sum"] = stringChoices
	result := objectSchema(root, "entity")
	result["$defs"] = schema{"include": compactInclude()}
	return result
}

// ReadDescription describes the arguments, direct includes, and dimensions of one selector.
type ReadDescription struct {
	InputSchema map[string]any           `json:"input_schema"`
	Relations   map[string]ReadRelation  `json:"relations"`
	Dimensions  map[string]ReadDimension `json:"dimensions,omitempty"`
}

// ReadRelation describes a direct include available along the selected path.
type ReadRelation struct {
	Target       string `json:"target"`
	Cardinality  string `json:"cardinality"`
	DefaultLimit int    `json:"default_limit"`
}

// DescribeRead requires one common account with all grants along the path.
func (r *TypedReader) DescribeRead(credential *policy.Credential, name string, path ...string) *ReadDescription {
	index := slices.IndexFunc(r.model.entities, func(e entityDescriptor) bool { return e.name == name })
	if index < 0 || len(path) >= maxReadDepth {
		return nil
	}
	accounts := r.rootAccounts(credential, index)
	if accounts == nil {
		return nil
	}
	var edge relationDescriptor
	for _, step := range path {
		match := slices.IndexFunc(r.model.relations, func(e relationDescriptor) bool { return e.from == index && e.name == step })
		if match < 0 {
			return nil
		}
		edge = r.model.relations[match]
		accounts = filterSchemaAccounts(accounts, edge.module)
		if len(accounts) == 0 {
			return nil
		}
		index = edge.to
	}
	entity := r.model.entities[index]
	props := selectorProperties()
	dimensions := r.model.describeDimensions(index, accounts, len(path)+1)
	sumChoices, dimensionGroups := addFieldProperties(props, entity, dimensions)
	required := []string{"entity"}
	if len(path) != 0 {
		addRelationProperties(props, enumSchema([]string{edge.name}))
		if edge.collection {
			limit := props["limit"].(schema)
			limit["default"] = defaultSelectorLimit(false)
			limit["description"] = "has_more signals more related rows."
		} else {
			setSingleLimit(props["limit"].(schema))
		}
		required = []string{"relation", "fields"}
	} else {
		addRootProperties(props, enumSchema([]string{name}), enumSchema(slices.Sorted(maps.Keys(accounts))), entity.demand.operation != "", entity.listOperation != "")
		if entity.listOperation != "" {
			groupFields := fieldChoices(entity, groupField)
			groups := schema{"$ref": "#/properties/fields/items"}
			if excluded := fieldChoices(entity, func(f fieldDescriptor) bool { return !groupField(f) }); len(excluded) != 0 {
				groups["not"] = enumSchema(excluded)
			}
			dateFields := fieldChoices(entity, dateOrderField)
			periodFields := slices.Clone(dateFields)
			var relatedGroupCount int
			var groupOnly []string
			for _, d := range dimensions {
				if groupField(d.field) {
					relatedGroupCount++
					if !filterField(d.field) {
						groupOnly = append(groupOnly, d.name)
					}
				}
				if dateOrderField(d.field) {
					periodFields = append(periodFields, d.name)
					if entity.owner != nil {
						relation, field, _ := strings.Cut(d.name, ".")
						if relation == entity.owner.reference.name && !strings.Contains(field, ".") {
							dateFields = append(dateFields, d.name)
						}
					}
				}
			}
			if len(groupOnly) != 0 {
				dimensionGroups = append(dimensionGroups, enumSchema(groupOnly))
			}
			if len(dimensionGroups) != 0 {
				groups = schema{"anyOf": append([]schema{groups}, dimensionGroups...)}
			}
			var dates, periods, sums schema
			if len(dateFields) != 0 {
				dates = enumSchema(dateFields)
			}
			if len(periodFields) != 0 {
				periods = enumSchema(periodFields)
			}
			if measures := fieldChoices(entity, sumField); len(measures) != 0 {
				props["sum"] = arraySchema(schema{"anyOf": sumChoices}, len(measures))
				sums = schema{"$ref": "#/properties/sum/items"}
			}
			addGroupProperties(props, groups, dates, periods, sums, min(runtimeReadLimits.Nodes, len(groupFields)+relatedGroupCount))
		}
	}
	result := objectSchema(props, required...)
	relations := r.relationMap(index, accounts, len(path)+1)
	if len(relations) != 0 {
		props["include"] = arraySchema(schemaRef("include"), len(relations))
		result["$defs"] = schema{"include": compactInclude()}
	}
	return &ReadDescription{InputSchema: result, Relations: relations, Dimensions: dimensionMetadata(dimensions)}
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
		limit["description"] = fmt.Sprintf("Max %d records, %d groups, or 1 with id. See has_more.", runtimeReadLimits.SelectorRows, maxGroupLimit)
	} else {
		setSingleLimit(limit)
	}
	if knownID {
		props["id"] = schema{"type": "integer", "minimum": 1, "description": "Select one account."}
	}
	if list {
		props["cursor"] = schema{"type": "string", "maxLength": maxCursorLength, "description": "Resume the same query. Omit offset."}
		props["offset"] = schema{"type": "integer", "minimum": 0, "maximum": runtimeReadLimits.Offset}
		props["count"] = schema{"type": "boolean"}
		props["total"] = schema{"type": "boolean", "description": "Count matches before paging. Omit with id."}
	}
}

func addGroupProperties(props, fields, dates, periods, sums schema, maximum int) {
	groups := fields
	desc := enumSchema([]string{"desc"})
	orders := []schema{schema{"properties": schema{"metric": schema{"const": "count"}, "direction": desc}, "required": []string{"metric"}, "not": schema{"required": []string{"field"}}}}
	orderFields := schema{"metric": schema{}, "field": schema{}, "direction": enumSchema([]string{"asc", "desc"})}
	if periods != nil {
		bucket := objectSchema(schema{"field": periods, "period": enumSchema(groupPeriods)}, "field", "period")
		bucket["description"] = "Calendar dates in America/Sao_Paulo. Weeks start Monday."
		groups = schema{"oneOf": []schema{fields, bucket}}
	}
	if dates != nil {
		orders = append(orders, schema{"properties": schema{"field": dates}, "required": []string{"field"}, "not": schema{"required": []string{"metric"}}})
	}
	if sums != nil {
		orders = append(orders, schema{"properties": schema{"metric": schema{"const": "sum"}, "field": sums, "direction": desc}, "required": []string{"metric", "field"}})
	}
	props["group_by"] = arraySchema(groups, maximum)
	sort := objectSchema(orderFields, "direction")
	sort["oneOf"] = orders
	order := arraySchema(sort, 1)
	order["description"] = "Nulls sort last."
	props["order_by"] = order
}

func selectorProperties() schema {
	return schema{"limit": schema{"type": "integer", "minimum": 1, "maximum": runtimeReadLimits.SelectorRows}}
}

const fieldsDescription = "Required for record reads and includes. Omit on a root read with count or sum."

func setSingleLimit(limit schema) {
	limit["maximum"] = 1
	limit["default"] = defaultSelectorLimit(true)
	limit["description"] = "Default 1 for a single record."
}

func addRelationProperties(props, relation schema) {
	props["relation"] = relation
	props["match"] = schema{"type": "boolean", "description": `Use "match":true to require a matching related row.`}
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

func (r *TypedReader) relationMap(index int, accounts map[string]map[catalog.Scope]policy.Grant, depth int) map[string]ReadRelation {
	result := make(map[string]ReadRelation)
	if depth >= maxReadDepth {
		return result
	}
	for _, edge := range r.model.relations {
		if edge.from != index || len(filterSchemaAccounts(accounts, edge.module)) == 0 {
			continue
		}
		cardinality := "one"
		if edge.collection {
			cardinality = "many"
		}
		result[edge.name] = ReadRelation{r.model.entities[edge.to].name, cardinality, defaultSelectorLimit(!edge.collection)}
	}
	return result
}

func compactSelection() schema {
	selection := selectorProperties()
	selection["fields"] = arraySchema(schema{"type": "string"}, runtimeReadLimits.Nodes)
	selection["fields"].(schema)["description"] = fieldsDescription
	selection["where"] = predicateArray(predicateSchema(
		schema{"type": "string"}, operatorNames(predicateOperators[:]), schema{"type": []string{"string", "integer", "boolean"}},
	))
	selection["include"] = arraySchema(schemaRef("include"), runtimeReadLimits.Nodes)
	return selection
}

func compactInclude() schema {
	props := compactSelection()
	addRelationProperties(props, schema{"type": "string"})
	return objectSchema(props, "relation", "fields")
}

func addFieldProperties(props schema, entity entityDescriptor, dimensions []describedDimension) (sums, dimensionGroups []schema) {
	type fieldGroup struct {
		kind, enumScope, description string
		detailOnly, singleAccount    bool
	}
	var choices []schema
	groupIndex := make(map[fieldGroup]int)
	for _, field := range entity.fields {
		group := fieldGroup{kind: readFieldType(field), description: field.description, detailOnly: field.observed == detailObservation, singleAccount: field.reference != nil}
		if !filterField(field) {
			group.enumScope = field.enumScope
		}
		if i, ok := groupIndex[group]; ok {
			choices[i]["enum"] = append(choices[i]["enum"].([]string), field.name)
			continue
		}
		choice := enumSchema([]string{field.name})
		choice["x-type"] = group.kind
		if group.description != "" {
			choice["description"] = group.description
		}
		if group.singleAccount {
			choice["x-single-account"] = true
		}
		if group.detailOnly {
			choice["x-detail-only"] = true
		}
		if group.enumScope != "" {
			choice["x-enum-values"] = enumChoices(field)
		}
		i := len(choices)
		if sumField(field) {
			sums = append(sums, schema{"$ref": fmt.Sprintf("#/properties/fields/items/anyOf/%d", i)})
		}
		groupIndex[group] = i
		choices = append(choices, choice)
	}
	fields := arraySchema(schema{"anyOf": choices}, len(entity.fields))
	fields["description"] = fieldsDescription
	props["fields"] = fields
	filterFields := slices.Clone(entity.fields)
	for _, dimension := range dimensions {
		field := dimension.field
		field.name = dimension.name
		filterFields = append(filterFields, field)
	}
	predicates, dimensionGroups := fieldPredicates(filterFields)
	if len(predicates) != 0 {
		items := objectSchema(schema{"field": schema{}, "operator": schema{}, "values": schema{"type": "array", "maxItems": runtimeReadLimits.InValues}}, "field", "operator", "values")
		items["oneOf"] = predicates
		props["where"] = predicateArray(items)
	}
	return sums, dimensionGroups
}

func readFieldType(field fieldDescriptor) string {
	if field.enumScope != "" {
		return "enum"
	}
	switch field.kind {
	case integer:
		return "integer"
	case decimal:
		if field.unit != "" {
			return "money"
		}
		return "decimal"
	case date:
		return "date"
	case timestamp:
		return "date-time"
	case boolType:
		return "boolean"
	default:
		return "string"
	}
}

// Fields with the same value and operator rules share one predicate schema.
func fieldPredicates(fields []fieldDescriptor) (predicates, dimensionGroups []schema) {
	type predicateGroup struct {
		names, operators []string
		values           schema
		groupDimension   bool
		singleAccount    bool
	}
	var groups []predicateGroup
	groupIndex := make(map[string]int)
	for _, field := range fields {
		if !filterField(field) {
			continue
		}
		values := predicateValues(field)
		operators := filterOperatorChoices(field)
		// Keep groupable paths in their own enums for reuse in group_by.
		dimension := strings.Contains(field.name, ".")
		groupDimension := dimension && groupField(field)
		singleAccount := (dimension && field.positiveID) || field.reference != nil
		key, _ := json.Marshal([]any{operators, values, groupDimension, singleAccount})
		i, exists := groupIndex[string(key)]
		if !exists {
			i = len(groups)
			groupIndex[string(key)] = i
			groups = append(groups, predicateGroup{operators: operators, values: values, groupDimension: groupDimension, singleAccount: singleAccount})
		}
		groups[i].names = append(groups[i].names, field.name)
	}
	for i, group := range groups {
		fields := enumSchema(group.names)
		if group.singleAccount {
			fields["x-single-account"] = true
		}
		predicates = append(predicates, schema{"properties": schema{
			"field": fields, "operator": enumSchema(group.operators), "values": schema{"items": group.values},
		}})
		if group.groupDimension {
			dimensionGroups = append(dimensionGroups, schema{"$ref": fmt.Sprintf("#/properties/where/items/oneOf/%d/properties/field", i)})
		}
	}
	return predicates, dimensionGroups
}

func predicateValues(field fieldDescriptor) schema {
	if choices := enumChoices(field); len(choices) != 0 {
		return enumSchema(choices)
	}
	values := schema{"type": "string", "maxLength": 256}
	switch field.kind {
	case integer:
		values = schema{"type": "integer"}
		if field.positiveID {
			values["minimum"] = 1
		}
	case boolType:
		values = schema{"type": "boolean"}
	case date:
		values["format"] = "date"
	case timestamp:
		values["format"] = "date-time"
	case decimal:
		values["pattern"] = `^-?[0-9]+(\.[0-9]+)?$`
	}
	return values
}

func schemaRef(name string) schema { return schema{"$ref": "#/$defs/" + name} }

func objectSchema(properties schema, required ...string) schema {
	result := schema{"type": "object", "additionalProperties": false, "properties": properties}
	if len(required) > 0 {
		result["required"] = required
	}
	return result
}

func enumSchema(values []string) schema { return schema{"enum": values} }

func arraySchema(items schema, maxItems int) schema {
	return schema{"type": "array", "items": items, "maxItems": maxItems}
}
