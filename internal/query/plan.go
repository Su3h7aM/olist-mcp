package query

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
	"github.com/jackc/pgx/v5/pgtype"
)

type readRequest struct {
	Entity  string        `json:"entity"`
	ID      int64         `json:"id,omitempty"`
	Offset  int           `json:"offset,omitempty"`
	After   *readBoundary `json:"-"`
	OrderBy []readOrder   `json:"order_by,omitempty"`
	GroupBy []readGroup   `json:"group_by,omitempty"`
	Total   bool          `json:"total,omitempty"`
	Count   bool          `json:"count,omitempty"`
	Sum     []string      `json:"sum,omitempty"`
	readSelection
}

type readSelection struct {
	Fields  []string        `json:"fields,omitempty"`
	Where   []readPredicate `json:"where,omitempty"`
	Include []readInclude   `json:"include,omitempty"`
	Limit   int             `json:"limit,omitempty"`
}

type readInclude struct {
	Relation string `json:"relation"`
	// Match also requires a matching child to return the parent.
	Match bool `json:"match,omitempty"`
	readSelection
}

type readPredicate struct {
	Field    string            `json:"field"`
	Operator string            `json:"operator"`
	Values   []json.RawMessage `json:"values"`
}

type readKey struct {
	AccountID string
	OlistID   int64
	Ordinal   *int64          `json:",omitempty"`
	Date      json.RawMessage `json:",omitempty"`
	NullDate  bool
}

// One grant per selected account. Policy supplies only read capabilities and
// translates fixed filters into mandatory predicates before calling the compiler.
type readGrant struct {
	AccountID   string
	AccountSlug string
	ReadModules map[string]bool
	Fixed       map[string][]readPredicate
}

type readLimits struct {
	Accounts, Nodes, SelectorRows, SelectedRows, Offset, InValues int
}

const (
	maxReadDepth     = 5
	defaultReadLimit = 10
)

func defaultSelectorLimit(toOne bool) int {
	if toOne {
		return 1
	}
	return defaultReadLimit
}

type readRefusal struct{ Code, Message string }

func (r readRefusal) Error() string { return r.Message }

var (
	deniedReadModule     = readRefusal{"permission_denied", "Select resources you can read in all selected accounts."}
	fixedFilterOverride  = readRefusal{"fixed_filter_override", "Remove the filter set by your access permissions."}
	unsupportedReadGrant = readRefusal{"unsupported_fixed_filter", "Select an account with supported fixed filters."}
)

type readPlan struct {
	Root         *selectorPlan
	AccountIDs   []string
	AccountSlugs []string
	ID           int64
	Offset       int
	After        *readBoundary
	EstRows      int
	Sort         *fieldReference
	Descending   bool
	GroupPeriods []string
	MetricSort   *readOrder
	Total        bool
	Count        bool
	Sum          []fieldDescriptor
}

type selectorPlan struct {
	Entity                 entityDescriptor
	Owner                  *selectorPlan
	Table                  string
	Fields                 []fieldReference
	Where                  []boundPredicate
	Fixed                  map[string][]boundPredicate
	Include, Dimensions    []includePlan
	Limit                  int
	Grouped                bool
	Observation            observation
	listInput, detailInput string
	dimensionInput         string
	dimensionLabel         string
}

type includePlan struct {
	Edge  relationDescriptor
	Match bool
	Child *selectorPlan
}

type boundPredicate struct {
	Field    fieldReference
	Operator string
	Values   []any
}

type planner struct {
	rootEntity  string
	model       readModel
	tableFor    func(string) (string, bool)
	grants      []readGrant
	limits      readLimits
	nodes, rows int
}

func (m readModel) planRead(tableFor func(string) (string, bool), request readRequest, grants []readGrant, limits readLimits) (readPlan, error) {
	var plan readPlan
	aggregate := request.Count || len(request.Sum) != 0
	fieldArg, allowedField := "fields", anyField
	if aggregate {
		const hint = "Remove this argument when you use count or sum."
		switch {
		case request.ID != 0:
			return plan, invalidArgument(request.Entity, "id", hint, nil)
		case len(request.Include) != 0:
			return plan, invalidArgument(request.Entity, "include", hint, nil)
		case len(request.Fields) != 0:
			return plan, invalidArgument(request.Entity, "fields", hint, nil)
		}
		if len(request.GroupBy) > limits.Nodes {
			return plan, nodeLimit(limits.Nodes)
		}
		for _, group := range request.GroupBy {
			request.Fields = append(request.Fields, group.Field)
		}
		fieldArg, allowedField = "group_by", groupField
	} else if len(request.GroupBy) != 0 {
		return plan, invalidArgument(request.Entity, "group_by", "Add count or sum to group records.", nil)
	}
	if len(grants) == 0 {
		return plan, deniedReadModule
	}
	if len(grants) > limits.Accounts {
		return plan, accountLimit(limits.Accounts)
	}
	switch {
	case request.ID < 0:
		return plan, invalidArgument(request.Entity, "id", "Use a positive integer.", nil)
	case request.ID > 0 && len(grants) != 1:
		return plan, invalidArgument(request.Entity, "accounts", "Select one account when you use id.", nil)
	case request.Offset != 0 && (request.ID > 0 || request.After != nil):
		return plan, invalidArgument(request.Entity, "offset", "Remove the offset when you use id or a cursor.", nil)
	case request.ID > 0 && request.After != nil:
		return plan, invalidArgument(request.Entity, "cursor", "Remove the cursor when you use id.", nil)
	case request.ID > 0 && request.Total:
		return plan, invalidArgument(request.Entity, "total", "Remove total when you use id.", nil)
	case request.ID > 0 && len(request.OrderBy) != 0:
		return plan, invalidArgument(request.Entity, "order_by", "Remove order_by when you use id.", nil)
	case request.ID > 0 && request.Limit > 1:
		return plan, invalidArgument(request.Entity, "limit", "Use a limit of 1 when you use id.", nil)
	}
	if request.Offset < 0 || request.Offset > limits.Offset {
		return plan, queryLimit("offset must be from 0 to %d. Use a smaller offset or use the page cursor.", limits.Offset)
	}
	grants = slices.Clone(grants)
	slices.SortFunc(grants, func(a, b readGrant) int { return strings.Compare(a.AccountID, b.AccountID) })
	for _, grant := range grants {
		var id pgtype.UUID
		if id.Scan(grant.AccountID) != nil || id.String() != grant.AccountID || slices.Contains(plan.AccountIDs, grant.AccountID) {
			return readPlan{}, deniedReadModule
		}
		plan.AccountIDs = append(plan.AccountIDs, grant.AccountID)
		plan.AccountSlugs = append(plan.AccountSlugs, grant.AccountSlug)
	}
	entity := slices.IndexFunc(m.entities, func(entity entityDescriptor) bool { return entity.name == request.Entity })
	if entity == -1 || m.entities[entity].operationFor(request.ID) == "" {
		return readPlan{}, invalidArgument(request.Entity, "entity", "Select an entity that supports this read.", nil)
	}
	p := planner{rootEntity: request.Entity, model: m, tableFor: tableFor, grants: grants, limits: limits}
	root, err := p.selector(entity, request.readSelection, "", fieldArg, allowedField, 1, 1, request.ID != 0)
	if err != nil {
		return readPlan{}, err
	}
	plan.Root, plan.ID, plan.Offset, plan.After, plan.EstRows = root, request.ID, request.Offset, request.After, p.rows
	plan.Count, plan.Total = request.Count, request.Total
	for i, group := range request.GroupBy {
		if group.Period != "" {
			if !dateOrderField(root.Fields[i].fieldDescriptor) {
				return readPlan{}, invalidArgument(request.Entity, argumentIndex("group_by", i)+".field", "Select a date field that supports periods.", fieldChoices(root.Entity, dateOrderField))
			}
			if !slices.Contains(groupPeriods, group.Period) {
				return readPlan{}, invalidArgument(request.Entity, argumentIndex("group_by", i)+".period", "Select a period.", groupPeriods)
			}
		}
		plan.GroupPeriods = append(plan.GroupPeriods, group.Period)
	}
	if len(request.Sum)+len(request.OrderBy) > p.limits.Nodes-p.nodes {
		return readPlan{}, nodeLimit(p.limits.Nodes)
	}
	for i, name := range request.Sum {
		field, ok := queryField(root.Entity, name)
		if !ok || !sumField(field) {
			return readPlan{}, invalidArgument(request.Entity, argumentIndex("sum", i), "Select a numeric field that supports sum.", fieldChoices(root.Entity, sumField))
		}
		if slices.Contains(request.Sum[:i], name) {
			return readPlan{}, invalidArgument(request.Entity, argumentIndex("sum", i), "Select each field once.", nil)
		}
		root.requireFor(field.observed, "sum of "+field.name)
		plan.Sum = append(plan.Sum, field)
	}
	if len(request.OrderBy) > 1 {
		return readPlan{}, invalidArgument(request.Entity, "order_by", "Select one sort key.", nil)
	}
	if len(request.OrderBy) == 1 {
		if err := plan.bindOrder(&p, entity, request.OrderBy[0]); err != nil {
			return readPlan{}, err
		}
	}
	if plan.After != nil && !plan.validBoundary() {
		return readPlan{}, invalidCursor
	}
	return plan, nil
}

func (p *readPlan) bindOrder(planner *planner, index int, order readOrder) error {
	if p.grouped() {
		return p.bindGroupOrder(order)
	}
	entity := p.Root.Entity
	if order.Metric != "" {
		return invalidArgument(entity.name, "order_by[0].field", "Select a date field that supports sorting.", fieldChoices(entity, dateOrderField))
	}
	field, err := planner.bindField(p.Root, index, order.Field, "order_by[0].field", 1, dateOrderField, p.Root.Owner != nil)
	if err != nil {
		return err
	}
	if field.target != nil && field.target != p.Root.Owner {
		return invalidArgument(entity.name, "order_by[0].field", "Select a date of the parent order.", nil)
	}
	if order.Direction != "asc" && order.Direction != "desc" {
		return invalidArgument(entity.name, "order_by[0].direction", "Select asc or desc.", nil)
	}
	p.Sort, p.Descending = &field, order.Direction == "desc"
	return nil
}

func (p *planner) selector(index int, s readSelection, prefix, fieldArg string, allowedField func(fieldDescriptor) bool, depth, parentRows int, toOne bool) (*selectorPlan, error) {
	plan, err := p.newSelector(index, 0)
	if err != nil {
		return nil, err
	}
	entity := plan.Entity
	limitPath := prefix + "limit"
	maxLimit := p.limits.SelectorRows
	if fieldArg == "group_by" {
		maxLimit = maxGroupLimit
	}
	if toOne {
		maxLimit = 1
	}
	if s.Limit == 0 {
		s.Limit = defaultSelectorLimit(toOne)
	}
	if s.Limit < 1 || s.Limit > maxLimit {
		return nil, queryLimit("%s must be from 1 to %d. Set it to a value in that range.", limitPath, maxLimit)
	}
	if depth > maxReadDepth {
		return nil, queryLimit("The maximum selector depth is %d. Remove a nested include.", maxReadDepth)
	}
	if p.nodes >= p.limits.Nodes {
		return nil, nodeLimit(p.limits.Nodes)
	}
	// Each page needs a lookahead row. A to-one edge uses its unique key.
	lookahead := 0
	if !toOne {
		lookahead = 1
	}
	permitted := (p.limits.SelectedRows-p.rows)/parentRows - lookahead
	if s.Limit > permitted {
		if permitted < 1 {
			return nil, queryLimit("The row budget is %d. No rows remain for %s. Reduce an earlier limit.", p.limits.SelectedRows, limitPath)
		}
		return nil, queryLimit("The row budget is %d. Set %s to %d or less.", p.limits.SelectedRows, limitPath, permitted)
	}
	rows := s.Limit + lookahead
	p.nodes++
	p.rows += rows * parentRows
	if fieldArg == "fields" && len(s.Fields) == 0 {
		return nil, invalidArgument(p.rootEntity, prefix+fieldArg, "Select at least one field.", fieldChoices(entity, allowedField))
	}
	if len(s.Fields) > p.limits.Nodes-p.nodes {
		return nil, nodeLimit(p.limits.Nodes)
	}
	p.nodes += len(s.Fields)
	plan.Limit, plan.Grouped = s.Limit, fieldArg == "group_by"
	if owner := entity.owner; owner != nil && depth == 1 {
		if p.nodes >= p.limits.Nodes {
			return nil, nodeLimit(p.limits.Nodes)
		}
		p.nodes++
		plan.Owner, err = p.newSelector(owner.reference.to, 1)
		if err != nil {
			return nil, err
		}
		if err := p.bindFixed(plan.Owner, nil); err != nil {
			return nil, err
		}
	}
	seenFields := make(map[string]bool, len(s.Fields))
	for i, name := range s.Fields {
		field, err := p.bindField(plan, index, name, argumentIndex(prefix+fieldArg, i), depth, allowedField, fieldArg == "group_by")
		if err != nil {
			return nil, err
		}
		if field.target != nil {
			field.target.requireFor(field.label.observed, "field "+name)
			if field.label.column != "" && field.label.column == field.target.Entity.categoryLabel.column {
				field.target.dimensionLabel = field.label.column
			}
		}
		if seenFields[name] {
			return nil, invalidArgument(p.rootEntity, argumentIndex(prefix+fieldArg, i), "Select each field once.", nil)
		}
		seenFields[name] = true
		plan.Fields = append(plan.Fields, field)
	}
	for i, pred := range s.Where {
		path := argumentIndex(prefix+"where", i)
		field, err := p.bindField(plan, index, pred.Field, path+".field", depth, filterField, true)
		if err != nil {
			return nil, err
		}
		bound, err := p.predicate(field, pred, path)
		if err != nil {
			return nil, err
		}
		plan.Where = append(plan.Where, bound)
		if field.target != nil {
			for _, filters := range field.target.Fixed {
				if slices.ContainsFunc(filters, func(f boundPredicate) bool { return f.Field.column == field.column }) {
					return nil, fixedFilterOverride
				}
			}
		}
	}
	if err := p.bindFixed(plan, s.Where); err != nil {
		return nil, err
	}
	seenEdges := make(map[string]bool, len(s.Include))
	for i, include := range s.Include {
		path := argumentIndex(prefix+"include", i)
		if seenEdges[include.Relation] {
			return nil, invalidArgument(p.rootEntity, path+".relation", "Select each relation once.", nil)
		}
		seenEdges[include.Relation] = true
		edgeIndex := slices.IndexFunc(p.model.relations, func(e relationDescriptor) bool {
			return e.from == index && e.name == include.Relation
		})
		if edgeIndex == -1 {
			return nil, invalidArgument(p.rootEntity, path+".relation", "Select an allowed relation.", p.relationChoices(index))
		}
		edge := p.model.relations[edgeIndex]
		child, err := p.selector(edge.to, include.readSelection, path+".", "fields", anyField, depth+1, parentRows*rows, !edge.collection)
		if err != nil {
			return nil, err
		}
		plan.requireFor(edge.fkObservation, "relation "+edge.name)
		plan.Include = append(plan.Include, includePlan{Edge: edge, Match: include.Match, Child: child})
	}
	return plan, nil
}

func (p *planner) newSelector(index, limit int) (*selectorPlan, error) {
	entity := p.model.entities[index]
	if !p.allowsModule(entity.module) {
		return nil, deniedReadModule
	}
	table, ok := p.tableFor(entity.name)
	if !ok || !columnName(table) {
		return nil, readRefusal{"resource_unavailable", "Select another resource and try again."}
	}
	return &selectorPlan{Entity: entity, Table: table, Limit: limit}, nil
}

func (p *planner) bindFixed(plan *selectorPlan, caller []readPredicate) error {
	for _, grant := range p.grants {
		if len(grant.Fixed[plan.Entity.name]) == 0 {
			continue
		}
		if plan.Fixed == nil {
			plan.Fixed = make(map[string][]boundPredicate)
		}
		for _, pred := range grant.Fixed[plan.Entity.name] {
			if slices.ContainsFunc(caller, func(caller readPredicate) bool { return caller.Field == pred.Field }) {
				return fixedFilterOverride
			}
			field, ok := queryField(plan.Entity, pred.Field)
			if !ok || !filterField(field) || field.reference != nil {
				return unsupportedReadGrant
			}
			bound, err := p.predicate(fieldReference{fieldDescriptor: field}, pred, "")
			if err != nil {
				return unsupportedReadGrant
			}
			plan.Fixed[grant.AccountID] = append(plan.Fixed[grant.AccountID], bound)
			plan.require(bound.Field.observed)
		}
	}
	return nil
}

func (s *selectorPlan) require(o observation) {
	s.Observation |= o
}

func (s *selectorPlan) requireFor(o observation, input string) {
	s.require(o)
	if s.listInput == "" && o&(listObservation|listKeyObservation) != 0 {
		s.listInput = input
	}
	if s.detailInput == "" && o&detailObservation != 0 {
		s.detailInput = input
	}
}

func queryField(entity entityDescriptor, name string) (fieldDescriptor, bool) {
	for _, field := range entity.fields {
		if field.name == name {
			return field, true
		}
	}
	return fieldDescriptor{}, false
}

func (p *planner) predicate(ref fieldReference, input readPredicate, path string) (boundPredicate, error) {
	field := ref.fieldDescriptor
	operator, known := vocabulary.Olist(vocabulary.Filter, "", input.Operator)
	if !known || !slices.Contains(filterOperators(field), operator) {
		return boundPredicate{}, invalidArgument(p.rootEntity, path+".operator", "Select an operator for this field.", filterOperatorChoices(field))
	}
	if operator == "in" {
		if len(input.Values) == 0 {
			return boundPredicate{}, invalidArgument(p.rootEntity, path+".values", "Supply at least one filter value.", nil)
		}
		if len(input.Values) > p.limits.InValues {
			return boundPredicate{}, queryLimit("%s accepts at most %d values. Use fewer filter values.", path, p.limits.InValues)
		}
	} else if len(input.Values) != 1 {
		return boundPredicate{}, invalidArgument(p.rootEntity, path+".values", "Supply one filter value for this operator.", nil)
	}
	if p.nodes >= p.limits.Nodes {
		return boundPredicate{}, nodeLimit(p.limits.Nodes)
	}
	p.nodes++
	bound := boundPredicate{Field: ref, Operator: operator, Values: make([]any, 0, len(input.Values))}
	for i, input := range input.Values {
		value, ok := predicateValue(field, input)
		if !ok {
			return boundPredicate{}, invalidArgument(p.rootEntity, argumentIndex(path+".values", i), filterValueHint(field), enumChoices(field))
		}
		bound.Values = append(bound.Values, value)
	}
	return bound, nil
}

func predicateValue(field fieldDescriptor, input json.RawMessage) (any, bool) {
	if len(input) > 256 || !json.Valid(input) || bytes.Equal(bytes.TrimSpace(input), []byte("null")) {
		return nil, false
	}
	if field.enumScope != "" {
		var slug string
		if json.Unmarshal(input, &slug) != nil {
			return nil, false
		}
		code, ok := vocabulary.Olist(vocabulary.Enum, field.enumScope, slug)
		if !ok {
			return nil, false
		}
		if field.enumSlug {
			return slug, true
		}
		if field.kind == integer {
			input = json.RawMessage(code)
		} else {
			return code, true
		}
	}
	switch field.kind {
	case integer:
		var number int64
		if err := json.Unmarshal(input, &number); err != nil {
			return nil, false
		}
		return number, !field.positiveID || number > 0
	case decimal:
		var value string
		var number pgtype.Numeric
		if json.Unmarshal(input, &value) != nil || !decimalString(value) || number.Scan(value) != nil || !number.Valid || number.NaN || number.InfinityModifier != pgtype.Finite {
			return nil, false
		}
		return number, true
	case boolType:
		var value bool
		err := json.Unmarshal(input, &value)
		return value, err == nil
	case date, timestamp:
		var value string
		if json.Unmarshal(input, &value) != nil {
			return nil, false
		}
		layout := time.DateOnly
		if field.kind == timestamp {
			layout = time.RFC3339
		}
		instant, err := time.Parse(layout, value)
		return instant, err == nil
	case text:
		var value string
		if json.Unmarshal(input, &value) != nil || strings.ContainsRune(value, 0) {
			return nil, false
		}
		return value, true
	default:
		return nil, false
	}
}

func decimalString(s string) bool {
	s = strings.TrimPrefix(s, "-")
	whole, fractional, hasPoint := strings.Cut(s, ".")
	return digitsOnly(whole) && (!hasPoint || digitsOnly(fractional))
}

func digitsOnly(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

func queryLimit(format string, args ...any) readRefusal {
	return readRefusal{"query_limit", fmt.Sprintf(format, args...)}
}

func accountLimit(maximum int) readRefusal {
	return queryLimit("The account limit is %d. Select fewer accounts.", maximum)
}

func nodeLimit(maximum int) readRefusal {
	return queryLimit("The query node limit is %d. Select fewer fields, filters, or relations.", maximum)
}
