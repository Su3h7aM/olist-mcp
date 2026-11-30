package query

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
	"github.com/jackc/pgx/v5/pgtype"
)

type readRequest struct {
	Entity  string   `json:"entity"`
	ID      int64    `json:"id,omitempty"`
	Offset  int      `json:"offset,omitempty"`
	After   *readKey `json:"-"`
	GroupBy []string `json:"group_by,omitempty"`
	Count   bool     `json:"count,omitempty"`
	Sum     []string `json:"sum,omitempty"`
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

const maxReadDepth = 5

type readRefusal struct{ Code, Message string }

func (r readRefusal) Error() string { return r.Message }

var (
	invalidReadSelection = readRefusal{"invalid_arguments", "Use fields and filters listed for the selected resource."}
	deniedReadModule     = readRefusal{"permission_denied", "Select resources you can read in all selected accounts."}
	unsupportedReadGrant = readRefusal{"unsupported_fixed_filter", "Select an account with supported fixed filters."}
	limitedRead          = readRefusal{"query_limit", "Select fewer rows, fields, relations, or filter values."}
)

type readPlan struct {
	Root         *selectorPlan
	AccountIDs   []string
	AccountSlugs []string
	ID           int64
	Offset       int
	After        *readKey
	EstRows      int
	Count        bool
	Sum          []fieldDescriptor
}

type selectorPlan struct {
	Entity      entityDescriptor
	Table       string
	Fields      []fieldDescriptor
	Where       []boundPredicate
	Fixed       map[string][]boundPredicate
	Include     []includePlan
	Limit       int
	Observation observation
}

type includePlan struct {
	Edge  relationDescriptor
	Match bool
	Child *selectorPlan
}

type boundPredicate struct {
	Field    fieldDescriptor
	Operator string
	Values   []any
}

type planner struct {
	model       readModel
	tableFor    func(string) (string, bool)
	grants      []readGrant
	limits      readLimits
	nodes, rows int
}

func (m readModel) planRead(tableFor func(string) (string, bool), request readRequest, grants []readGrant, limits readLimits) (readPlan, error) {
	var plan readPlan
	aggregate := request.Count || len(request.Sum) != 0
	if aggregate {
		if request.ID != 0 || request.After != nil || len(request.Include) != 0 || len(request.Fields) != 0 {
			return plan, readRefusal{"invalid_arguments", "Use groups and metrics in a separate query from record fields or relations."}
		}
		request.Fields = request.GroupBy
	} else if len(request.GroupBy) != 0 || len(request.Fields) == 0 {
		return plan, invalidReadSelection
	}
	if len(grants) == 0 {
		return plan, deniedReadModule
	}
	if len(grants) > limits.Accounts {
		return plan, readRefusal{"query_limit", "Select fewer accounts."}
	}
	if request.ID < 0 || request.ID > 0 && (len(grants) != 1 || request.Offset != 0 || request.After != nil || request.Limit > 1) || request.After != nil && request.Offset != 0 {
		return plan, invalidReadSelection
	}
	if request.Offset < 0 || request.Offset > limits.Offset {
		return plan, readRefusal{"query_limit", "Use a smaller offset or use the page cursor."}
	}
	if request.ID > 0 {
		request.Limit = 1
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
	if request.After != nil && (request.After.OlistID < 1 || !slices.Contains(plan.AccountIDs, request.After.AccountID)) {
		return readPlan{}, invalidReadSelection
	}
	entity := slices.IndexFunc(m.entities, func(entity entityDescriptor) bool { return entity.name == request.Entity })
	if entity == -1 || request.ID == 0 && m.entities[entity].listOperation == "" || request.ID != 0 && m.entities[entity].demand.operation == "" {
		return readPlan{}, invalidReadSelection
	}
	p := planner{model: m, tableFor: tableFor, grants: grants, limits: limits}
	root, err := p.selector(entity, request.readSelection, 1, 1, request.ID != 0)
	if err != nil {
		return readPlan{}, err
	}
	if len(request.Sum) > p.limits.Nodes-p.nodes {
		return readPlan{}, limitedRead
	}
	for i, name := range request.Sum {
		field, ok := queryField(root.Entity, name)
		if !ok || field.kind != decimal || slices.Contains(request.Sum[:i], name) {
			return readPlan{}, invalidReadSelection
		}
		root.require(field.observed)
		plan.Sum = append(plan.Sum, field)
	}
	if aggregate && slices.ContainsFunc(root.Fields, func(f fieldDescriptor) bool { return f.documentPath != "" }) {
		return readPlan{}, invalidReadSelection
	}
	plan.Root, plan.ID, plan.Offset, plan.After, plan.EstRows = root, request.ID, request.Offset, request.After, p.rows
	plan.Count = request.Count
	return plan, nil
}

func (p *planner) selector(index int, s readSelection, depth, parentRows int, toOne bool) (*selectorPlan, error) {
	entity := p.model.entities[index]
	for _, grant := range p.grants {
		if entity.module != "" && !grant.ReadModules[entity.module] {
			return nil, deniedReadModule
		}
	}
	table, ok := p.tableFor(entity.name)
	if !ok || !columnName(table) {
		return nil, readRefusal{"resource_unavailable", "Select another resource and try again."}
	}
	if toOne && s.Limit == 0 {
		s.Limit = 1
	}
	if s.Limit < 1 || s.Limit > p.limits.SelectorRows || toOne && s.Limit != 1 {
		return nil, readRefusal{"query_limit", "Use a smaller selector limit."}
	}
	// Reserve one lookahead row for each paged selector. A to-one edge
	// already has a unique key and needs no lookahead.
	rows := s.Limit
	if !toOne {
		if rows >= p.limits.SelectedRows {
			return nil, limitedRead
		}
		rows++
	}
	if depth > maxReadDepth || p.nodes >= p.limits.Nodes || rows > (p.limits.SelectedRows-p.rows)/parentRows {
		return nil, limitedRead
	}
	p.nodes++
	p.rows += rows * parentRows
	if depth > 1 && len(s.Fields) == 0 || len(s.Fields) > len(entity.fields) || len(s.Include) > len(p.model.relations) {
		return nil, invalidReadSelection
	}
	if len(s.Fields) > p.limits.Nodes-p.nodes {
		return nil, limitedRead
	}
	p.nodes += len(s.Fields)
	plan := &selectorPlan{Entity: entity, Table: table, Limit: s.Limit}
	seenFields := make(map[string]bool, len(s.Fields))
	for _, name := range s.Fields {
		field, ok := queryField(entity, name)
		if !ok || seenFields[name] {
			return nil, invalidReadSelection
		}
		seenFields[name] = true
		plan.Fields = append(plan.Fields, field)
		plan.require(field.observed)
	}
	for _, pred := range s.Where {
		bound, err := p.predicate(entity, pred)
		if err != nil {
			return nil, err
		}
		plan.Where = append(plan.Where, bound)
		plan.require(bound.Field.observed)
	}
	for _, grant := range p.grants {
		if len(grant.Fixed[entity.name]) == 0 {
			continue
		}
		if plan.Fixed == nil {
			plan.Fixed = make(map[string][]boundPredicate)
		}
		for _, pred := range grant.Fixed[entity.name] {
			if slices.ContainsFunc(s.Where, func(caller readPredicate) bool { return caller.Field == pred.Field }) {
				return nil, readRefusal{"fixed_filter_override", "Remove the filter set by your access permissions."}
			}
			bound, err := p.predicate(entity, pred)
			if err != nil {
				return nil, unsupportedReadGrant
			}
			plan.Fixed[grant.AccountID] = append(plan.Fixed[grant.AccountID], bound)
			plan.require(bound.Field.observed)
		}
	}
	seenEdges := make(map[string]bool, len(s.Include))
	for _, include := range s.Include {
		if seenEdges[include.Relation] {
			return nil, invalidReadSelection
		}
		seenEdges[include.Relation] = true
		edgeIndex := slices.IndexFunc(p.model.relations, func(e relationDescriptor) bool {
			return e.from == index && e.name == include.Relation
		})
		if edgeIndex == -1 {
			return nil, invalidReadSelection
		}
		edge := p.model.relations[edgeIndex]
		child, err := p.selector(edge.to, include.readSelection, depth+1, parentRows*rows, !edge.collection)
		if err != nil {
			return nil, err
		}
		plan.require(edge.fkObservation)
		plan.Include = append(plan.Include, includePlan{Edge: edge, Match: include.Match, Child: child})
	}
	return plan, nil
}

func (s *selectorPlan) require(o observation) {
	if o != eitherObservation {
		s.Observation |= o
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

func (p *planner) predicate(entity entityDescriptor, input readPredicate) (boundPredicate, error) {
	field, exists := queryField(entity, input.Field)
	operator, known := vocabulary.Olist(vocabulary.Filter, "", input.Operator)
	if !exists || field.indexKey == "" || !known || len(input.Values) == 0 {
		return boundPredicate{}, invalidReadSelection
	}
	switch operator {
	case "in":
		if len(input.Values) > p.limits.InValues {
			return boundPredicate{}, readRefusal{"query_limit", "Use fewer values in the filter."}
		}
	case "gte", "lte":
		if field.rangeKey == "" || len(input.Values) != 1 {
			return boundPredicate{}, invalidReadSelection
		}
	case "eq":
		if len(input.Values) != 1 {
			return boundPredicate{}, invalidReadSelection
		}
	default:
		return boundPredicate{}, invalidReadSelection
	}
	if p.nodes >= p.limits.Nodes {
		return boundPredicate{}, limitedRead
	}
	p.nodes++
	bound := boundPredicate{Field: field, Operator: operator, Values: make([]any, 0, len(input.Values))}
	for _, input := range input.Values {
		value, ok := predicateValue(field, input)
		if !ok {
			return boundPredicate{}, invalidReadSelection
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
		return number, field.column != "olist_id" || number > 0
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
