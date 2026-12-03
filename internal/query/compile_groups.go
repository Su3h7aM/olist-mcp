package query

import (
	"strconv"
	"strings"
)

func (b *sqlRead) groupStatement(plan readPlan, root, source string, aliases dimensionAliases, predicates []string, limit int) string {
	const alias = "g"
	account := root + ".account_id"
	if len(plan.Root.Fields) == 0 {
		// Ungrouped aggregates return one row per account, even when no record matches.
		account = "selected.account_id"
		source = "unnest(" + accountArray + ") AS selected(account_id) LEFT JOIN " + source +
			" ON " + root + ".account_id=selected.account_id AND " + strings.Join(predicates, " AND ")
	} else {
		source += where(predicates)
	}
	groupBy := []string{account}
	columns := []string{account + " AS account_id"}
	keys := []sortKey{{expr: alias + ".account_id", kind: "uuid"}}
	var group, issues, metrics []string
	for i, field := range plan.Root.Fields {
		expr := b.referenceColumn(aliases, root, field)
		if period := plan.GroupPeriods[i]; period != "" {
			expr = b.periodStart(expr, field.kind, period)
			field.kind = date
		}
		name := "k" + strconv.Itoa(i)
		groupBy = append(groupBy, expr)
		columns = append(columns, expr+" AS "+name)
		key := sortKey{expr: alias + "." + name, kind: field.kind}
		keys = append(keys, key)
		value, issue := b.fieldValue(field.fieldDescriptor, key.expr, alias)
		if field.label.name != "" {
			label := "label" + strconv.Itoa(i)
			columns = append(columns, "min("+aliases[field.target]+"."+ident(field.label.column)+") AS "+label)
			value = "CASE WHEN " + key.expr + " IS NOT NULL THEN jsonb_build_object('id'," + value + ",'label'," + alias + "." + label + ") END"
		}
		group = append(group, b.arg(field.name, "text"), value)
		if issue != "" {
			issues = append(issues, issue)
		}
	}
	var metricKey sortKey
	if plan.Count {
		columns = append(columns, "count("+root+"."+ident(plan.Root.Entity.orderKey)+") AS row_count")
		metrics = append(metrics, "'count'", alias+".row_count")
		if plan.MetricSort != nil && plan.MetricSort.Metric == "count" {
			metricKey = sortKey{expr: alias + ".row_count", kind: integer, desc: true}
		}
	}
	if len(plan.Sum) != 0 {
		var sums []string
		for i, field := range plan.Sum {
			name := "m" + strconv.Itoa(i)
			columns = append(columns, "sum("+root+"."+ident(field.column)+") AS "+name)
			sum := alias + "." + name
			if plan.MetricSort != nil && plan.MetricSort.Metric == "sum" && plan.MetricSort.Field == field.name {
				metricKey = sortKey{expr: sum, kind: decimal, desc: true}
			}
			if field.unit != "" {
				sum = "round(" + sum + ",2)"
			}
			sums = append(sums, b.arg(field.name, "text"), b.decimalValue(sum, field.unit))
		}
		metrics = append(metrics, "'sum'", jsonObject(sums))
	}
	if metricKey.expr != "" {
		keys = append([]sortKey{metricKey}, keys...)
	}
	ordering := orderBy(keys)
	tuple := "jsonb_build_array(" + strings.Join(keyExpressions(keys), ",") + ")"
	statement := "WITH grouped AS (SELECT " + strings.Join(columns, ",") + " FROM " + source + " GROUP BY " + strings.Join(groupBy, ",") + "),"
	page := "SELECT " + alias + ".* FROM grouped " + alias
	if plan.After != nil {
		page += b.seekGroups(keys, tuple, plan.After)
	}
	page += ordering + " LIMIT " + b.arg(limit, "bigint")
	if plan.Offset > 0 {
		page += " OFFSET " + b.arg(plan.Offset, "bigint")
	}
	data := "jsonb_build_object('group'," + jsonObject(group) + ",'metrics'," + jsonObject(metrics) + ")"
	return statement + totalCTE(plan.Total, "grouped") + "group_page AS (" + page + ") " +
		"SELECT " + alias + ".account_id::text,NULL::bigint,NULL::bigint," + data + "," + projectionIssue(issues) + "," + tuple + "," + totalValue(plan.Total) +
		" FROM " + pageSource(plan.Total, "group_page "+alias) + ordering
}

func (b *sqlRead) periodStart(expr string, kind fieldType, period string) string {
	if kind == timestamp {
		expr = "(" + expr + " AT TIME ZONE 'America/Sao_Paulo')"
	} else {
		expr += "::timestamp"
	}
	return "date_trunc(" + b.arg(period, "text") + "," + expr + ")::date"
}

// Recover the boundary from the grouped input so an obsolete key or metric
// cannot silently resume a page. Long keys use a fixed-size locator.
func (b *sqlRead) seekGroups(keys []sortKey, tuple string, boundary *readBoundary) string {
	expressions := keyExpressions(keys)
	var comparisons []string
	if boundary.Locator != nil {
		comparisons = append(comparisons, "sha256(convert_to("+tuple+"::text,'UTF8'))="+b.arg(boundary.Locator, "bytea"))
	} else {
		for i, value := range groupBoundaryValues(boundary.Group) {
			comparisons = append(comparisons, expressions[i]+" IS NOT DISTINCT FROM "+b.keyArgument(keys[i].kind, value))
		}
	}
	var values []string
	for i, expr := range expressions {
		name := "v" + strconv.Itoa(i)
		expressions[i] = expr + " AS " + name
		values = append(values, "boundary."+name)
	}
	return " CROSS JOIN (SELECT " + strings.Join(expressions, ",") + " FROM grouped g" + where(comparisons) + ") boundary" +
		where([]string{afterKeys(keys, values, "false")})
}
