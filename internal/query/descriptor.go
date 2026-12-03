package query

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog/naming"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

type fieldType string

const (
	integer   fieldType = "bigint"
	decimal   fieldType = "numeric"
	text      fieldType = "text"
	date      fieldType = "date"
	timestamp fieldType = "timestamp with time zone"
	boolType  fieldType = "boolean"
)

type observation uint8

const eitherObservation observation = 0

const (
	listObservation observation = 1 << iota
	detailObservation
	listKeyObservation
)

type fieldDescriptor struct {
	name, column, storageType string
	kind                      fieldType
	unit                      string
	documentPath, description string
	enumScope                 string
	enumSlug, positiveID      bool
	enumValues                []enumValue
	observed                  observation
	reference                 *referenceField
	// rangeKey is empty for fields without ordered predicates. indexKey is
	// the next column after account_id, or empty when this field cannot be filtered.
	rangeKey, indexKey string
}

type referenceField struct {
	target     string
	foreignKey string
}

type enumValue struct{ code, slug string }

type entityDescriptor struct {
	name, module, resource  string
	softDelete, missedScans bool
	detailPresent           string
	orderKey                string
	fields                  []fieldDescriptor
	categoryLabel           fieldDescriptor
	// A known record uses a catalog GET and binds the entity's Olist ID
	// to its sole path parameter. Owned records use the parent's demand.
	listOperation string
	owner         *listOwner
	demand        recordDemand
}

type listOwner struct {
	reference, collection relationDescriptor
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
	// embedded marks a collection that a parent response carries, so its
	// observation is not an age check on the read (D0079). parent names the
	// entity that holds the observation column.
	embedded                       bool
	parent                         string
	fkObservation                  observation
	checkedAt, collectionOperation string
}

type readModel struct {
	entities  []entityDescriptor
	relations []relationDescriptor
}

// relationRequirements binds the query graph to the replica registry. The
// lookup takes a reviewed entity name.
func (m readModel) relationRequirements(tableFor func(string) (string, bool)) ([]replica.Relation, error) {
	checks := make([]replica.Relation, 0, len(m.relations))
	seen := make(map[[3]string]bool)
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
		key := [3]string{sourceTable, edge.foreignKey, targetTable}
		if seen[key] {
			continue
		}
		seen[key] = true
		fields := make(map[string]string, len(target.fields))
		for _, field := range target.fields {
			if field.documentPath == "" && field.reference == nil {
				fields[field.column] = field.storageType
			}
		}
		if label := target.categoryLabel; label.column != "" {
			fields[label.column] = label.storageType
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
		if names[entity.name] || !naming.Slug(entity.name) || !columnName(entity.orderKey) || entity.module != "" && !naming.Slug(entity.module) {
			return fmt.Errorf("invalid entity descriptor %q", entity.name)
		}
		names[entity.name] = true
		fields := make(map[string]bool, len(entity.fields))
		for _, field := range entity.fields {
			if fields[field.name] || !naming.Slug(field.name) || !columnName(field.column) ||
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
			edge.module != m.entities[edge.to].module ||
			(edge.checkedAt != "" && (!edge.collection || !columnName(edge.checkedAt) || edge.collectionOperation == "")) || slices.ContainsFunc(m.relations[:i], func(previous relationDescriptor) bool {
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
