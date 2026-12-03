package query

import (
	"slices"
	"strings"
)

// A dimension ends at a reviewed field. Every hop uses an existing to-one
// relation and a target with its own list or detail observation.
type dimensionPath struct {
	edges        []relationDescriptor
	field, label fieldDescriptor
}

func (m readModel) dimension(index int, name string, depth int) (dimensionPath, bool) {
	var path dimensionPath
	for relation, tail, more := strings.Cut(name, "."); more; relation, tail, more = strings.Cut(name, ".") {
		if depth == maxReadDepth {
			return dimensionPath{}, false
		}
		i := slices.IndexFunc(m.relations, func(edge relationDescriptor) bool {
			return edge.from == index && (edge.name == relation || relation == "category" && m.categoryPath(edge) == relation) && m.dimensionEdge(edge)
		})
		if i < 0 {
			return dimensionPath{}, false
		}
		edge := m.relations[i]
		path.edges = append(path.edges, edge)
		index, name, depth = edge.to, tail, depth+1
	}
	entity := m.entities[index]
	path.field, path.label = entity.dimensionField(name)
	return path, len(path.edges) != 0 && path.field.name != ""
}

func (m readModel) dimensionEdge(edge relationDescriptor) bool {
	target := m.entities[edge.to]
	return !edge.collection && (target.listOperation != "" || target.demand.operation != "")
}

// Use category as the dimension name when there is one category relation.
// The declared relation name remains available for both paths and includes.
func (m readModel) categoryPath(edge relationDescriptor) string {
	isCategory := func(edge relationDescriptor) bool {
		name := m.entities[edge.to].name
		return !edge.collection && (name == "product_categories" || name == "revenue_expense_categories")
	}
	if isCategory(edge) && !slices.ContainsFunc(m.relations, func(other relationDescriptor) bool {
		return other.from == edge.from && other.name != edge.name && (other.name == "category" || isCategory(other))
	}) {
		return "category"
	}
	return ""
}

func (e entityDescriptor) businessKey() string {
	switch e.name {
	case "contacts":
		return "tax_id"
	case "sellers":
		return "cpf"
	case "products", "stock_items":
		return "sku"
	default:
		return ""
	}
}

func (e entityDescriptor) dimensionField(name string) (field, label fieldDescriptor) {
	// The seller tax ID is always a CPF. Both names refer to the same column.
	if e.name == "sellers" && name == "tax_id" {
		name = e.businessKey()
	}
	switch {
	case name == e.businessKey() && name != "":
		field, _ = queryField(e, name)
	case name == "id":
		var labelName string
		switch e.name {
		case "sellers", "contacts", "revenue_expense_categories", "stock_items":
			labelName = "name"
		case "product_categories":
			label = e.categoryLabel
		case "products":
			labelName = "description"
		}
		if labelName != "" {
			label, _ = queryField(e, labelName)
		}
		if label.name != "" {
			field, _ = queryField(e, name)
		}
	case e.name == "orders" && (name == "created_at" || name == "status"):
		field, _ = queryField(e, name)
	}
	return field, label
}

type fieldReference struct {
	fieldDescriptor
	target         *selectorPlan
	label          fieldDescriptor
	referenceTable string
}

func (p *planner) bindField(plan *selectorPlan, index int, name, argument string, depth int, allowed func(fieldDescriptor) bool, paths bool) (fieldReference, error) {
	entity := plan.Entity
	field, found := queryField(entity, name)
	var path dimensionPath
	if !found && paths {
		if strings.Count(name, ".") > maxReadDepth-depth {
			return fieldReference{}, queryLimit("The maximum selector depth is %d. Use a shorter field path.", maxReadDepth)
		}
		path, found = p.model.dimension(index, name, depth)
		field = path.field
	}
	if !found || !allowed(field) {
		return fieldReference{}, invalidArgument(p.rootEntity, argument, "Select an allowed field.", fieldChoices(entity, allowed))
	}
	for _, edge := range path.edges {
		if !p.allowsModule(edge.module) {
			return fieldReference{}, deniedReadModule
		}
		entity = p.model.entities[edge.to]
	}
	key := entity.businessKey()
	localKey := field.positiveID || field.name == "code" && (entity.name == "contacts" || entity.name == "stock_items") ||
		field.name == "tax_id_display" && entity.name == "contacts"
	if paths && len(p.grants) > 1 && localKey {
		hint := "Select one account to use this field."
		if key != "" && field.reference == nil {
			prefix := name[:strings.LastIndexByte(name, '.')+1]
			hint = "Select one account to use this field, or use " + prefix + key + "."
		}
		return fieldReference{}, invalidArgument(p.rootEntity, argument, hint, nil)
	}
	ref := fieldReference{fieldDescriptor: field}
	if field.reference != nil {
		table, ok := p.tableFor(field.reference.target)
		if !ok || !columnName(table) {
			return fieldReference{}, readRefusal{"resource_unavailable", "Select another resource and try again."}
		}
		ref.referenceTable = table
	}
	input := "field " + name
	if len(path.edges) != 0 {
		for _, edge := range path.edges {
			plan.requireFor(edge.fkObservation, input)
			child, err := p.dimensionTarget(plan, edge, input)
			if err != nil {
				return fieldReference{}, err
			}
			plan = child
		}
		ref.target, ref.label = plan, path.label
		ref.name = name
	}
	plan.requireFor(field.observed, input)
	return ref, nil
}

func (p *planner) dimensionTarget(parent *selectorPlan, edge relationDescriptor, input string) (*selectorPlan, error) {
	if parent.Owner != nil && parent.Entity.owner.reference == edge {
		return parent.Owner, nil
	}
	for _, dimension := range parent.Dimensions {
		if dimension.Edge.name == edge.name {
			return dimension.Child, nil
		}
	}
	if p.nodes >= p.limits.Nodes {
		return nil, nodeLimit(p.limits.Nodes)
	}
	p.nodes++
	child, err := p.newSelector(edge.to, 1)
	if err != nil {
		return nil, err
	}
	child.dimensionInput = input
	if child.Entity.listOperation != "" {
		child.requireFor(listObservation, input)
	}
	// The target must be complete before a null value can mean unassigned.
	if child.Entity.demand.operation != "" {
		child.requireFor(detailObservation, input)
	}
	if err := p.bindFixed(child, nil); err != nil {
		return nil, err
	}
	parent.Dimensions = append(parent.Dimensions, includePlan{Edge: edge, Child: child})
	return child, nil
}

func (s *selectorPlan) relations() []includePlan {
	return slices.Concat(s.Include, s.Dimensions)
}
