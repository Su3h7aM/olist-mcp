package query

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/catalog/naming"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

type fieldType string

const (
	integer fieldType = "bigint"
	decimal fieldType = "numeric"
	text    fieldType = "text"
)

type observation uint8

const (
	listObservation observation = iota + 1
	detailObservation
	eitherObservation
)

type fieldDescriptor struct {
	name, column, module string
	kind                 fieldType
	unit                 string
	documentPath         string
	enumScope            string
	enumValues           []enumValue
	observed             observation
	// rangeKey is empty for fields without ordered predicates. indexKey is
	// the next column after account_id, or empty for an account-range scan.
	rangeKey, indexKey string
}

type enumValue struct{ code, slug string }

type entityDescriptor struct {
	name, module string
	orderKey     string
	fields       []fieldDescriptor
	// A known record uses a catalog GET and binds the entity's Olist ID
	// to its sole path parameter. Owned records use the parent's demand.
	listOperation string
	demand        recordDemand
}

type recordDemand struct {
	operation, pathParameter string
}

type relationDescriptor struct {
	name, module string
	from, to     int
	foreignKey   string
	// A collection stores the foreign key on the destination table. A
	// reference stores it on the source. The other end always uses id.
	collection bool
	observed   observation
}

type readModel struct {
	entities  []entityDescriptor
	relations []relationDescriptor
}

// relationRequirements binds the query graph to the replica registry. The
// lookup takes a reviewed resource name, including the path for owned rows.
func (m readModel) relationRequirements(tableFor func(string) (string, bool)) ([]replica.Relation, error) {
	checks := make([]replica.Relation, 0, len(m.relations))
	for _, edge := range m.relations {
		source, target := m.entities[edge.from], m.entities[edge.to]
		if edge.collection {
			source, target = target, source
		}
		sourceTable, sourceFound := tableFor(source.name)
		targetTable, targetFound := tableFor(target.name)
		if !sourceFound || !columnName(sourceTable) || !targetFound || !columnName(targetTable) {
			return nil, fmt.Errorf("missing or invalid replica table for %s -> %s", source.name, target.name)
		}
		fields := make(map[string]string, len(target.fields))
		for _, field := range target.fields {
			if field.documentPath == "" {
				fields[field.column] = string(field.kind)
			}
		}
		checks = append(checks, replica.Relation{
			SourceTable: sourceTable, SourceColumn: edge.foreignKey,
			TargetTable: targetTable, TargetFields: fields,
		})
	}
	return checks, nil
}

func (m readModel) validate() error {
	names := make(map[string]bool, len(m.entities))
	for _, entity := range m.entities {
		if names[entity.name] || !columnName(entity.orderKey) || !naming.Slug(entity.module) {
			return fmt.Errorf("invalid entity descriptor %q", entity.name)
		}
		names[entity.name] = true
		fields := make(map[string]bool, len(entity.fields))
		for _, field := range entity.fields {
			if fields[field.name] || !naming.Slug(field.name) || !columnName(field.column) || field.module != entity.module ||
				(field.rangeKey != "" && (field.rangeKey != field.column || field.enumScope != "" || field.kind == text)) ||
				(field.indexKey != "" && field.indexKey != field.column) || (field.enumScope != "" && len(field.enumValues) == 0) {
				return fmt.Errorf("invalid field descriptor %s.%s", entity.name, field.name)
			}
			fields[field.name] = true
		}
	}
	for i, edge := range m.relations {
		if edge.from < 0 || edge.from >= len(m.entities) || edge.to < 0 || edge.to >= len(m.entities) ||
			!naming.Slug(edge.name) || !columnName(edge.foreignKey) || !strings.HasSuffix(edge.foreignKey, "_id") ||
			edge.module != m.entities[edge.to].module || slices.ContainsFunc(m.relations[:i], func(previous relationDescriptor) bool {
			return previous.from == edge.from && previous.name == edge.name
		}) {
			return fmt.Errorf("invalid relation descriptor %q", edge.name)
		}
	}
	return nil
}

func columnName(name string) bool {
	return naming.Slug(name) && !slices.Contains([]string{"raw", "list_item", "detail", "markers"}, name)
}

func rootDescriptor(list, detail string, fields []fieldDescriptor) (entityDescriptor, error) {
	var op catalog.Operation
	var demand recordDemand
	if detail != "" {
		get, exists := catalog.ByID(detail)
		if !exists || get.Method != "GET" || get.List || !get.JSON || len(get.PathParams) != 1 || get.PathParams[0].Type != "integer" {
			return entityDescriptor{}, fmt.Errorf("invalid detail demand for %s", detail)
		}
		op = get
		demand = recordDemand{operation: detail, pathParameter: get.PathParams[0].Name}
	}
	if list != "" {
		all, exists := catalog.ByID(list)
		if !exists || all.Method != "GET" || !all.List || !all.JSON || len(all.PathParams) != 0 || detail != "" && all.Scope() != op.Scope() {
			return entityDescriptor{}, fmt.Errorf("invalid list demand for %s", list)
		}
		op = all
	}
	source, _, _ := strings.Cut(strings.TrimPrefix(op.Path, "/"), "/{")
	name, found := vocabulary.English(vocabulary.Resource, "", source)
	scope := op.Scope()
	if !found || scope.Capability != catalog.Read {
		return entityDescriptor{}, fmt.Errorf("missing entity or module name for %s", op.ID)
	}
	for i := range fields {
		fields[i].module = scope.Module
	}
	return entityDescriptor{
		name: name, module: scope.Module, orderKey: "olist_id", listOperation: list, demand: demand, fields: fields,
	}, nil
}
