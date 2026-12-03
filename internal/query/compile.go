package query

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

type readStatement struct {
	SQL  string
	Args []any
	// The runner must bind the proved scan revisions in plan account order.
	// This is a one-based SQL argument number. A known-ID read uses zero.
	ScanRevisions int
}

// The driver cannot encode this value as bigint[]. A list cannot execute
// before the runner replaces it with verified revisions.
type pendingScanRevisions struct{}

func (s readStatement) bindRevisions(revisions []int64) (readStatement, error) {
	if s.ScanRevisions == 0 || len(revisions) != len(s.Args[0].([]string)) || slices.ContainsFunc(revisions, func(revision int64) bool { return revision < 1 }) {
		return readStatement{}, errors.New("invalid scan revisions for read statement")
	}
	s.Args = slices.Clone(s.Args)
	s.Args[s.ScanRevisions-1] = slices.Clone(revisions)
	s.ScanRevisions = 0
	return s, nil
}

func (m readModel) compileRead(tableFor func(string) (string, bool), request readRequest, grants []readGrant, limits readLimits) (readStatement, []readDemand, readPlan, error) {
	plan, err := m.planRead(tableFor, request, grants, limits)
	if err != nil {
		return readStatement{}, nil, readPlan{}, err
	}
	return plan.statement(), plan.demands(), plan, nil
}

type readDemand struct {
	Entity      string
	Relation    []string
	Whole       bool
	Observation observation
	Operation   string
	IDParameter string
	ID          int64
}

func (p readPlan) demands() []readDemand {
	extent := p.extentRoot()
	root := readDemand{Entity: extent.Entity.name, Whole: p.ID == 0, Observation: extent.Observation, Operation: extent.Entity.listOperation}
	if p.ID > 0 {
		root.Operation, root.IDParameter, root.ID = p.Root.Entity.demand.operation, p.Root.Entity.demand.pathParameter, p.ID
	}
	demands := appendReadDemands([]readDemand{root}, p.Root, nil)
	if p.Root.Owner != nil {
		demands = appendReadDemands(demands, p.Root.Owner, []string{p.Root.Entity.owner.reference.name})
	}
	return demands
}

func appendReadDemands(out []readDemand, selector *selectorPlan, path []string) []readDemand {
	for _, include := range selector.relations() {
		child := include.Child
		childPath := append(slices.Clone(path), include.Edge.name)
		out = append(out, readDemand{
			Entity: child.Entity.name, Relation: childPath, Observation: child.Observation,
			Operation: child.Entity.demand.operation, IDParameter: child.Entity.demand.pathParameter,
		})
		out = appendReadDemands(out, child, childPath)
	}
	return out
}

func (p readPlan) statement() readStatement {
	return p.statementForExtent(nil, "")
}

func (p readPlan) statementForExtent(proofs []readGeneration, resource string) readStatement {
	b := sqlRead{args: []any{p.AccountIDs}, accounts: p.AccountIDs, slugs: p.AccountSlugs}
	const alias = "root"
	from, aliases := b.rootSource(p.Root, alias)
	predicates := b.conditions(p.Root, alias, aliases)
	extentAlias := alias
	if p.Root.Owner != nil {
		extentAlias = aliases[p.Root.Owner]
		predicates = append(predicates, visibleRow(p.Root.Owner, extentAlias))
		predicates = append(predicates, b.fixedConditions(p.Root.Owner, extentAlias)...)
	}
	generation := 0
	if p.ID > 0 {
		predicates = append(predicates, alias+".olist_id="+b.arg(p.ID, "bigint"))
	} else {
		predicates = append(predicates, b.rootMembership(extentAlias, resource, proofs))
		if proofs == nil {
			generation = len(b.args)
		}
	}
	limit := p.Root.Limit
	if p.ID == 0 {
		limit++
	}
	if p.grouped() {
		statement := b.groupStatement(p, alias, from, aliases, predicates, limit)
		return readStatement{SQL: statement, Args: b.args, ScanRevisions: generation}
	}
	matched := from + where(predicates)
	selected := scanColumns(p.Root)
	columns := columnList(selected, alias)
	tie := []string{alias + ".account_id", extentAlias + ".olist_id"}
	pageTie := []string{alias + ".account_id", alias + ".olist_id"}
	ordinal := "NULL::bigint"
	if p.Root.Owner != nil {
		ordinal = alias + ".ordinal"
		tie = append(tie, ordinal)
		pageTie = append(pageTie, ordinal)
		columns += "," + extentAlias + ".olist_id"
	}
	ordering := " ORDER BY " + strings.Join(tie, ",")
	pageOrdering := " ORDER BY " + strings.Join(pageTie, ",")
	key := "NULL::jsonb"
	var after string
	if p.After != nil {
		after = "(" + strings.Join(tie, ",") + ")>" + b.rowTieKey(p.After.Row)
	}
	if p.Sort != nil {
		expr := aliases.column(alias, *p.Sort)
		dateKey := sortKey{expr: expr, kind: p.Sort.kind, desc: p.Descending}
		dateKeyFromPage := dateKey
		if p.Sort.target != nil {
			columns += "," + expr + " AS sort_date"
			dateKeyFromPage.expr = alias + ".sort_date"
		} else if !slices.Contains(selected, p.Sort.column) {
			columns += "," + expr
		}
		ordering = rowOrder(dateKey, tie)
		pageOrdering = rowOrder(dateKeyFromPage, pageTie)
		key = "to_jsonb(" + dateKeyFromPage.expr + ")"
		if p.After != nil {
			boundary := "NULL::" + string(p.Sort.kind)
			if !p.After.Row.NullDate {
				boundary = b.keyArgument(p.Sort.kind, p.After.Row.Date)
			}
			after = afterKeys([]sortKey{dateKey}, []string{boundary}, after)
		}
	}
	if after != "" {
		predicates = append(predicates, after)
	}
	var page strings.Builder
	page.WriteString("WITH " + totalCTE(p.Total, matched) + "root_page AS MATERIALIZED (SELECT " + columns)
	page.WriteString(" FROM " + from + where(predicates))
	page.WriteString(ordering + " LIMIT " + b.arg(limit, "bigint"))
	if p.Offset > 0 {
		page.WriteString(" OFFSET " + b.arg(p.Offset, "bigint"))
	}
	page.WriteString(") ")
	projection, joins, issue := b.projection(p.Root, alias)
	page.WriteString("SELECT " + alias + ".account_id::text," + alias + ".olist_id," + ordinal + "," + projection + "," + issue + "," + key + "," + totalValue(p.Total))
	page.WriteString(" FROM " + pageSource(p.Total, "root_page "+alias) + joins + pageOrdering)
	return readStatement{SQL: page.String(), Args: b.args, ScanRevisions: generation}
}

func rowOrder(dateKey sortKey, tie []string) string {
	keys := []sortKey{dateKey}
	for _, expr := range tie {
		keys = append(keys, sortKey{expr: expr})
	}
	return orderBy(keys)
}

func totalCTE(requested bool, source string) string {
	if !requested {
		return ""
	}
	return "total_rows AS (SELECT count(*) AS total FROM " + source + "),"
}

func totalValue(requested bool) string {
	if !requested {
		return "NULL::bigint"
	}
	return "total_rows.total"
}

// A left join keeps the total available even when paging returns no rows.
func pageSource(requested bool, page string) string {
	if !requested {
		return page
	}
	return "total_rows LEFT JOIN " + page + " ON true"
}

func (b *sqlRead) rowTieKey(key *readKey) string {
	tie := b.arg(key.AccountID, "text") + "::uuid," + b.arg(key.OlistID, "bigint")
	if key.Ordinal != nil {
		tie += "," + b.arg(*key.Ordinal, "bigint")
	}
	return "(" + tie + ")"
}

const accountArray = "($1::text[])::uuid[]"

type sqlRead struct {
	args       []any
	accounts   []string
	aliases    int
	slugs      []string
	references map[string]string
}

func (b *sqlRead) arg(value any, kind string) string {
	b.args = append(b.args, value)
	return "$" + strconv.Itoa(len(b.args)) + "::" + kind
}

func (b *sqlRead) rootMembership(alias, resource string, proofs []readGeneration) string {
	var revisions any = pendingScanRevisions{}
	var scopes []windowMemberScope
	if proofs != nil {
		values := make([]*int64, len(proofs))
		scopes = make([]windowMemberScope, 0)
		for i, proof := range proofs {
			if proof.Window != nil {
				scopes = append(scopes, proof.Window.membership(b.accounts[i])...)
			} else {
				values[i] = &proof.Revision
			}
		}
		revisions = values
	}
	arg := b.arg(revisions, "bigint[]")
	revision := "(" + arg + ")[array_position(" + accountArray + "," + alias + ".account_id)]"
	membership := listMembership(alias, revision)
	if len(scopes) > 0 {
		membership = "(" + membership + " OR " + b.windowMembership(alias, resource, scopes) + ")"
	}
	return membership
}

func (b *sqlRead) alias() string {
	b.aliases++
	return "q" + strconv.Itoa(b.aliases)
}

type dimensionAliases map[*selectorPlan]string

func (a dimensionAliases) column(root string, field fieldReference) string {
	if field.target != nil {
		root = a[field.target]
	}
	return root + "." + ident(field.column)
}

func (b *sqlRead) rootSource(plan *selectorPlan, alias string) (string, dimensionAliases) {
	if plan.Owner == nil {
		return b.source(plan, alias)
	}
	const ownerAlias = "owner"
	aliases := dimensionAliases{plan.Owner: ownerAlias}
	var source strings.Builder
	source.WriteString(replicaTable(plan.Owner.Table) + " " + ownerAlias + " JOIN " + replicaTable(plan.Table) + " " + alias + " ON " +
		joinOn(plan.Entity.owner.collection, ownerAlias, alias))
	b.dimensionJoins(&source, aliases, plan.Owner, ownerAlias)
	b.referenceJoins(&source, plan.Owner, ownerAlias)
	b.dimensionJoins(&source, aliases, plan, alias)
	b.referenceJoins(&source, plan, alias)
	return "(" + source.String() + ")", aliases
}

func (b *sqlRead) source(plan *selectorPlan, alias string) (string, dimensionAliases) {
	from := replicaTable(plan.Table) + " " + alias
	if len(plan.Dimensions) == 0 && !hasReferences(plan) {
		return from, nil
	}
	var joins strings.Builder
	aliases := make(dimensionAliases)
	b.dimensionJoins(&joins, aliases, plan, alias)
	b.referenceJoins(&joins, plan, alias)
	return "(" + from + joins.String() + ")", aliases
}

func (b *sqlRead) dimensionJoins(joins *strings.Builder, aliases dimensionAliases, plan *selectorPlan, parent string) {
	for _, relation := range plan.Dimensions {
		child := relation.Child
		alias := b.alias()
		aliases[child] = alias
		conditions := []string{joinOn(relation.Edge, parent, alias), visibleRow(child, alias)}
		conditions = append(conditions, b.fixedConditions(child, alias)...)
		joins.WriteString(" LEFT JOIN " + replicaTable(child.Table) + " " + alias + " ON " + strings.Join(conditions, " AND "))
		b.dimensionJoins(joins, aliases, child, alias)
		b.referenceJoins(joins, child, alias)
	}
}

func referenceFields(plan *selectorPlan, includeFields bool, visit func(fieldReference)) {
	if includeFields {
		for _, field := range plan.Fields {
			if field.reference != nil {
				visit(field)
			}
		}
	}
	for _, filter := range plan.Where {
		if filter.Field.reference != nil {
			visit(filter.Field)
		}
	}
}

func hasReferences(plan *selectorPlan) bool {
	found := false
	referenceFields(plan, plan.Grouped, func(fieldReference) { found = true })
	return found
}

func referenceJoin(table, alias, parent, column string) string {
	return " LEFT JOIN " + replicaTable(table) + " " + alias + " ON " + alias + ".account_id=" + parent + ".account_id AND " + alias + ".id=" + parent + "." + ident(column)
}

func (b *sqlRead) referenceJoins(joins *strings.Builder, plan *selectorPlan, parent string) {
	referenceFields(plan, plan.Grouped, func(field fieldReference) {
		if b.references == nil {
			b.references = make(map[string]string)
		}
		key := parent + "." + field.name
		if _, ok := b.references[key]; ok {
			return
		}
		alias := b.alias()
		b.references[key] = alias
		joins.WriteString(referenceJoin(field.referenceTable, alias, parent, field.reference.foreignKey))
	})
}

func (b *sqlRead) referenceColumn(aliases dimensionAliases, root string, field fieldReference) string {
	if field.reference != nil {
		return b.references[root+"."+field.name] + ".olist_id"
	}
	return aliases.column(root, field)
}

func (b *sqlRead) conditions(plan *selectorPlan, alias string, aliases dimensionAliases) []string {
	predicates := []string{alias + ".account_id=ANY(" + accountArray + ")", visibleRow(plan, alias)}
	for _, filter := range plan.Where {
		predicates = append(predicates, b.filter(b.referenceColumn(aliases, alias, filter.Field), filter))
	}
	predicates = append(predicates, b.fixedConditions(plan, alias)...)
	for _, include := range plan.Include {
		if include.Match {
			child := b.alias()
			from, aliases := b.source(include.Child, child)
			conditions := append(b.conditions(include.Child, child, aliases), joinOn(include.Edge, alias, child))
			predicates = append(predicates, "EXISTS (SELECT FROM "+from+where(conditions)+")")
		}
	}
	return predicates
}

func (b *sqlRead) fixedConditions(plan *selectorPlan, alias string) []string {
	var predicates []string
	for _, account := range b.accounts {
		if filters := plan.Fixed[account]; len(filters) > 0 {
			scope := alias + ".account_id<>" + b.arg(account, "text") + "::uuid"
			fixed := b.accountFilters(filters, alias)
			predicates = append(predicates, "("+scope+" OR ("+strings.Join(fixed, " AND ")+"))")
		}
	}
	return predicates
}

func (b *sqlRead) accountFilters(filters []boundPredicate, alias string) []string {
	predicates := make([]string, 0, len(filters))
	for _, filter := range filters {
		predicates = append(predicates, b.filter(alias+"."+ident(filter.Field.column), filter))
	}
	return predicates
}

func (b *sqlRead) filter(column string, filter boundPredicate) string {
	kind := string(filter.Field.kind)
	switch filter.Operator {
	case "in":
		values := make([]string, 0, len(filter.Values))
		for _, value := range filter.Values {
			values = append(values, b.arg(value, kind))
		}
		return column + " IN (" + strings.Join(values, ",") + ")"
	case "gte":
		return column + ">=" + b.arg(filter.Values[0], kind)
	case "lte":
		return column + "<=" + b.arg(filter.Values[0], kind)
	default:
		return column + "=" + b.arg(filter.Values[0], kind)
	}
}

func (b *sqlRead) projection(plan *selectorPlan, alias string) (string, string, string) {
	var pairs, issues []string
	var joins strings.Builder
	for _, field := range plan.Fields {
		column := alias + "." + ident(field.column)
		if field.reference != nil {
			refAlias := b.alias()
			joins.WriteString(referenceJoin(field.referenceTable, refAlias, alias, field.reference.foreignKey))
			column = refAlias + ".olist_id"
		}
		value, issue := b.fieldValue(field.fieldDescriptor, column, alias)
		if issue != "" {
			issues = append(issues, issue)
		}
		pairs = append(pairs, b.arg(field.name, "text"), value)
	}
	for _, include := range plan.Include {
		edge, child := include.Edge, include.Child
		source, nested, result := b.alias(), b.alias(), b.alias()
		from, aliases := b.source(child, source)
		conditions := append(b.conditions(child, source, aliases), joinOn(edge, alias, source))
		key := ident(child.Entity.orderKey)
		limit := child.Limit
		if edge.collection {
			limit++
		}
		rows := "SELECT " + columnList(scanColumns(child), source) + " FROM " + from +
			where(conditions) + " ORDER BY " + source + "." + key + " LIMIT " + b.arg(limit, "bigint")
		var page, hasMore string
		if edge.collection {
			candidates := b.alias()
			page = "WITH " + candidates + " AS MATERIALIZED (" + rows + ") "
			pageLimit := b.arg(child.Limit, "bigint")
			rows = "SELECT * FROM " + candidates + " ORDER BY " + key + " LIMIT " + pageLimit
			hasMore = "(SELECT count(*)>" + pageLimit + " FROM " + candidates + ")"
		}
		data, descendants, issue := b.projection(child, nested)
		projection := "SELECT " + nested + "." + key + " AS position," + data + " AS data," + issue + " AS issue FROM (" + rows + ") " + nested + descendants
		if edge.collection {
			projection = page + "SELECT jsonb_build_object('rows',COALESCE(jsonb_agg(data ORDER BY position),'[]'::jsonb),'has_more'," +
				hasMore + ") AS data,min(issue) AS issue FROM (" + projection + ") " + b.alias()
		}
		joins.WriteString(" LEFT JOIN LATERAL (" + projection + ") " + result + " ON true")
		pairs = append(pairs, b.arg(edge.name, "text"), result+".data")
		issues = append(issues, result+".issue")
	}
	return jsonObject(pairs), joins.String(), projectionIssue(issues)
}

func (b *sqlRead) fieldValue(field fieldDescriptor, column, alias string) (value, issue string) {
	switch {
	case field.documentPath != "":
		return "replace(" + b.arg(field.documentPath, "text") + ",'{id}'," + column + "::text)||'?contas='||(" + b.arg(b.slugs, "text[]") + ")[array_position(" + accountArray + "," + alias + ".account_id)]", ""
	case field.enumScope != "":
		value = b.enumValue(field, column)
		return value, "CASE WHEN " + column + " IS NOT NULL AND " + value + " IS NULL THEN 'unknown_enum' END"
	case field.kind == decimal:
		return b.decimalValue(column, field.unit), ""
	default:
		return column, ""
	}
}

func projectionIssue(issues []string) string {
	if len(issues) == 0 {
		return "NULL::text"
	}
	return "COALESCE(" + strings.Join(issues, ",") + ")"
}

func (b *sqlRead) decimalValue(value, unit string) string {
	if unit == "" {
		return value + "::text"
	}
	return "CASE WHEN " + value + " IS NOT NULL THEN jsonb_build_object('amount'," + value + "::text,'currency'," + b.arg(unit, "text") + ") END"
}

// jsonb_build_object accepts at most 100 arguments on default installations.
func jsonObject(pairs []string) string {
	var objects []string
	for batch := range slices.Chunk(pairs, 100) {
		objects = append(objects, "jsonb_build_object("+strings.Join(batch, ",")+")")
	}
	if len(objects) == 0 {
		return "'{}'::jsonb"
	}
	return strings.Join(objects, "||")
}

func (b *sqlRead) enumValue(field fieldDescriptor, column string) string {
	var result strings.Builder
	result.WriteString("(CASE " + column + "::text")
	for _, value := range field.enumValues {
		code := value.code
		if field.enumSlug {
			code = value.slug
		}
		result.WriteString(" WHEN " + b.arg(code, "text") + " THEN " + b.arg(value.slug, "text"))
	}
	result.WriteString(" END)")
	return result.String()
}

// scanColumns includes join keys needed after paging, along with the projection.
func scanColumns(plan *selectorPlan) []string {
	columns := []string{"account_id", plan.Entity.orderKey}
	seen := map[string]bool{"account_id": true, plan.Entity.orderKey: true}
	add := func(column string) {
		if !seen[column] {
			columns = append(columns, column)
			seen[column] = true
		}
	}
	for _, field := range plan.Fields {
		add(field.column)
	}
	for _, include := range plan.Include {
		if include.Edge.collection {
			add("id")
		} else {
			add(include.Edge.foreignKey)
		}
	}
	return columns
}

func joinOn(edge relationDescriptor, parent, child string) string {
	parentKey, childKey := edge.foreignKey, "id"
	if edge.collection {
		parentKey, childKey = childKey, parentKey
	}
	return child + ".account_id=" + parent + ".account_id AND " + child + "." + ident(childKey) + "=" + parent + "." + ident(parentKey)
}

func columnList(columns []string, alias string) string {
	qualified := make([]string, len(columns))
	for i, column := range columns {
		qualified[i] = alias + "." + ident(column)
	}
	return strings.Join(qualified, ",")
}

func where(predicates []string) string { return " WHERE " + strings.Join(predicates, " AND ") }
func ident(name string) string         { return pgx.Identifier{name}.Sanitize() }
func replicaTable(name string) string {
	return pgx.Identifier{"replica", name}.Sanitize()
}
