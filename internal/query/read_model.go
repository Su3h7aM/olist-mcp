package query

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

const documentURL = "document_url"

func buildReadModel(specs []replica.ResourceSpec, columns map[string][]replica.ReadColumn) (readModel, error) {
	var model readModel
	index := make(map[string]int, len(specs))
	sources := make(map[string]string, len(specs))
	enums := make(map[string][]enumValue)
	for _, item := range vocabulary.Inventory() {
		switch item.Kind {
		case vocabulary.Table:
			if table, ok := vocabulary.English(item.Kind, item.Scope, item.Olist); ok {
				source := item.Olist
				if item.Scope != "" {
					source = item.Scope + "/" + source
				}
				sources[table] = source
			}
		case vocabulary.Enum:
			if slug, ok := vocabulary.English(item.Kind, item.Scope, item.Olist); ok {
				enums[item.Scope] = append(enums[item.Scope], enumValue{code: item.Olist, slug: slug})
			}
		}
	}
	for _, spec := range specs {
		table := spec.TableName()
		if _, ok := sources[table]; !ok {
			return readModel{}, fmt.Errorf("missing query vocabulary table %q", table)
		}
		if len(columns[table]) == 0 {
			return readModel{}, fmt.Errorf("missing replica read columns for %s", table)
		}
		entity, err := registryEntity(spec, columns[table], enums)
		if err != nil {
			return readModel{}, err
		}
		index[spec.Name] = len(model.entities)
		model.entities = append(model.entities, entity)
	}
	for _, spec := range specs {
		if spec.Parent.Name == "" {
			continue
		}
		entity := &model.entities[index[spec.Name]]
		for parent, depth := spec.Parent.Name, 0; entity.module == "" && parent != ""; depth++ {
			if depth == len(specs) {
				return readModel{}, fmt.Errorf("replica parent cycle for %s", spec.Name)
			}
			i, ok := index[parent]
			if !ok {
				return readModel{}, fmt.Errorf("missing parent %q for %s", parent, spec.Name)
			}
			entity.module = model.entities[i].module
			parent = specs[i].Parent.Name
		}
	}
	if err := model.addRelations(specs, index, sources); err != nil {
		return readModel{}, err
	}
	for i, spec := range specs {
		if spec.ReadListFromParent && model.entities[i].owner == nil {
			return readModel{}, fmt.Errorf("missing list owner for %s", spec.Name)
		}
	}
	return model, model.validate()
}

func registryEntity(spec replica.ResourceSpec, columns []replica.ReadColumn, enums map[string][]enumValue) (entityDescriptor, error) {
	entity := entityDescriptor{name: spec.TableName(), resource: spec.Name, orderKey: "olist_id"}
	if spec.Parent.Name == "" {
		if spec.ListOperation != "" {
			op, _ := catalog.ByID(spec.ListOperation)
			if op.Method != "GET" || !op.JSON || op.Scope().Capability != catalog.Read || len(op.PathParams) != 0 {
				return entity, fmt.Errorf("invalid list operation %s", spec.ListOperation)
			}
			entity.listOperation, entity.module = op.ID, op.Scope().Module
		}
		if spec.Detail.Operation != "" {
			op, _ := catalog.ByID(spec.Detail.Operation)
			if op.Method == "GET" && op.Scope().Capability == catalog.Read {
				if entity.module == "" {
					entity.module = op.Scope().Module
				}
				if (spec.HasDetailStage() || entity.listOperation == "") && op.JSON && len(op.PathParams) == 1 && op.PathParams[0].Type == "integer" && op.Scope().Module == entity.module {
					entity.demand = recordDemand{op.ID, op.PathParams[0].Name}
				}
			}
		}
	}
	observations := spec.FieldObservations()
	enumFields := spec.ReadEnums()
	for _, column := range columns {
		switch column.Name {
		case replica.CategoryTreePath:
			if entity.name != "product_categories" || column.Type != "text" {
				return entity, fmt.Errorf("invalid category label %s.%s", entity.name, column.Name)
			}
			entity.categoryLabel = fieldDescriptor{name: "full_path", column: column.Name, kind: text, storageType: column.Type, observed: listObservation}
			continue
		case "detail":
			entity.detailPresent = "detail IS NOT NULL"
		case "detail_loaded":
			if entity.detailPresent == "" {
				entity.detailPresent = "detail_loaded"
			}
		case "ordinal":
			entity.orderKey = "ordinal"
		case "deleted_at":
			entity.softDelete = true
		case "missed_scans":
			entity.missedScans = true
		}
		if !spec.IsReadDataColumn(column.Name) || column.Type == "jsonb" {
			// JSON objects require reviewed nested fields before we expose them.
			continue
		}
		observed := eitherObservation
		observation, projected := observations[column.Name]
		if projected {
			switch {
			case observation.List && !observation.Detail:
				observed = listObservation
			case observation.Detail && !observation.List:
				observed = detailObservation
			}
		}
		field, err := registryField(entity.name, column, observed, observation.Money, enumFields[column.Name], enums)
		if err != nil {
			return entity, err
		}
		field.description = observation.Description
		if spec.ReadListFromParent && field.kind == decimal {
			// The parent foreign key limits the item scan before these predicates apply.
			field.rangeKey = field.column
		}
		entity.fields = append(entity.fields, field)
	}
	if spec.Parent.Name == "" && spec.HasDetailStage() && entity.detailPresent == "" {
		return entity, fmt.Errorf("missing detail observation column for %s", entity.name)
	}
	if entity.name == "invoices" {
		op, ok := catalog.ByID(catalog.InvoiceDocument)
		if !ok || len(op.PathParams) != 1 {
			return entity, fmt.Errorf("missing invoice document operation")
		}
		path := "/v1" + strings.Replace(op.Path, "{"+op.PathParams[0].Name+"}", "{id}", 1)
		entity.fields = append(entity.fields, fieldDescriptor{name: documentURL, column: "olist_id", kind: text, observed: eitherObservation, documentPath: path})
	}
	return entity, nil
}

type relationNames struct{ source, target string }

func (m *readModel) addRelations(specs []replica.ResourceSpec, index map[string]int, sources map[string]string) error {
	review, err := vocabulary.RelationTargets()
	if err != nil {
		return err
	}
	names := make(map[relationNames][]string)
	for key, target := range review {
		name, _ := vocabulary.English(key.Kind, key.Scope, key.Olist)
		pair := relationNames{key.Scope, target}
		names[pair] = append(names[pair], name)
	}
	for from, spec := range specs {
		parentColumn, hasParent := spec.ParentColumn()
		for _, ref := range spec.Relations {
			to, ok := index[ref.Target.Name]
			if !ok {
				return fmt.Errorf("missing replica relation target %s", ref.Target.Name)
			}
			source, target := m.entities[from], m.entities[to]
			// A table that names one target twice tells the two references apart by
			// their column, not by the one reviewed name of the pair.
			duplicated := 0
			for _, other := range spec.Relations {
				if other.Target == ref.Target {
					duplicated++
				}
			}
			name := strings.TrimSuffix(ref.Column, "_id")
			if choices := names[relationNames{sources[source.name], target.name}]; len(choices) == 1 && duplicated == 1 {
				name = choices[0]
			}
			fkObservation := eitherObservation
			if !hasParent {
				if spec.ListWritesReference(ref.Column) {
					fkObservation = listKeyObservation
				} else {
					fkObservation = detailObservation
				}
			}
			edge := relationDescriptor{name: name, module: target.module, from: from, to: to, foreignKey: ref.Column, fkObservation: fkObservation}
			if err := m.addReferenceField(edge); err != nil {
				return err
			}
			m.relations = append(m.relations, edge)

			// Owned rows and explicitly named inverse links form collections. Only
			// the relation that names the parent owns the collection: a second
			// relation to the same target is a plain reference (D0073).
			choices := names[relationNames{sources[target.name], source.name}]
			owned := hasParent && ref.Column == parentColumn
			inverse := !owned && duplicated == 1 && len(choices) == 1 && !slices.ContainsFunc(specs[to].Relations, func(r replica.ResourceRelation) bool {
				return r.Target.Name == spec.Name
			})
			if owned || inverse {
				name := strings.TrimPrefix(source.name, name+"_")
				if len(choices) == 1 {
					name = choices[0]
					if !owned && !strings.HasSuffix(name, "s") {
						name = source.name
					}
				}
				checkedAt, operation := spec.ReadCollectionCheck()
				embedded, parent := false, ""
				if owned {
					// An owned collection carries its own observation on the parent
					// (D0079), and the response that refreshes it is the parent's.
					if collection, ok := specs[to].Collection(spec.Resource); ok {
						embedded, parent = true, specs[to].Name
						checkedAt = collection.ObservationColumn("checked_at")
						if operation = specs[to].Detail.Operation; operation == "" {
							operation = specs[to].ListOperation
						}
					}
				}
				collection := relationDescriptor{name: name, module: source.module,
					from: to, to: from, foreignKey: ref.Column, collection: true, embedded: embedded, parent: parent,
					fkObservation: detailObservation, checkedAt: checkedAt, collectionOperation: operation}
				m.relations = append(m.relations, collection)
				if owned && spec.ReadListFromParent {
					if !embedded || target.listOperation == "" || target.owner != nil || source.orderKey != "ordinal" {
						return fmt.Errorf("invalid list owner for %s", spec.Name)
					}
					m.entities[from].owner = &listOwner{edge, collection}
					m.entities[from].listOperation = target.listOperation
				}
			}
		}
	}
	return nil
}

func (m *readModel) addReferenceField(edge relationDescriptor) error {
	entity, target := &m.entities[edge.from], m.entities[edge.to]
	name := edge.name + "_id"
	for _, field := range entity.fields {
		if field.name == name || field.column == name && field.reference == nil {
			return fmt.Errorf("synthetic reference collision %s.%s", entity.name, name)
		}
	}
	entity.fields = append(entity.fields, fieldDescriptor{
		name: name, column: edge.foreignKey, kind: integer, storageType: "bigint", positiveID: true,
		indexKey: edge.foreignKey, observed: edge.fkObservation,
		reference:   &referenceField{target: target.name, foreignKey: edge.foreignKey},
		description: "Partial list responses can retain an earlier reference when they omit its identity.",
	})
	return nil
}

func registryField(table string, col replica.ReadColumn, observed observation, money bool, enum replica.ReadEnum, enums map[string][]enumValue) (fieldDescriptor, error) {
	f := fieldDescriptor{name: col.Name, column: col.Name, kind: fieldType(col.Type), storageType: col.Type, observed: observed}
	if f.kind == "integer" || f.kind == "smallint" {
		f.kind = integer
	}
	if col.Name == "olist_id" {
		f.name = "id"
		f.positiveID = true
	}
	// The registry says whether the contract carries money in this field. The
	// name of a column says nothing about the units of its value.
	if f.kind == decimal && money {
		f.unit = "BRL"
	}
	switch f.kind {
	case integer, decimal, text, boolType, date, timestamp:
	default:
		return f, fmt.Errorf("unsupported replica field type %s.%s: %s", table, col.Name, col.Type)
	}
	// The former read model used reviewed API names for these two columns.
	switch {
	case table == "orders" && col.Name == "total_value":
		f.name, _ = vocabulary.English(vocabulary.Field, "#/components/schemas/ListagemPedidoModelResponse", "valor")
	case table == "products" && col.Name == "name":
		f.name, _ = vocabulary.English(vocabulary.Field, "#/components/schemas/ObterProdutoModelResponse", "descricao")
	}
	if enum.Scope != "" {
		f.enumScope, f.enumSlug, f.enumValues = enum.Scope, enum.Slug, enums[enum.Scope]
	}

	if col.Index != "" {
		f.indexKey = col.Name
		if f.enumScope == "" && (f.kind == integer || f.kind == decimal || f.kind == date || f.kind == timestamp) {
			f.rangeKey = col.Name
		}
	}
	return f, nil
}
