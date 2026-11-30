package query

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Check the parent before any join to its items. An unobserved collection
// cannot prove an empty result, even if there are no stored item rows.
func (r *TypedReader) proveOwnedRows(ctx context.Context, tx pgx.Tx, plan readPlan, from, conditions, account string, args []any) (*readGap, error) {
	const parentAlias, itemAlias = "root", "item"
	item, parent := plan.Root, plan.Root.Owner
	originalConditions := conditions
	b := sqlRead{args: args}
	var detailFilter bool
	for _, filter := range plan.extentPredicates(account) {
		if filter.Field.observed&detailObservation != 0 {
			detailFilter = true
			conditions += " AND " + b.filter(parentAlias+"."+ident(filter.Field.column), filter)
		}
	}
	if detailFilter {
		parentOnly := *parent
		parentOnly.Dimensions = nil
		if gap, err := r.proveRelations(ctx, tx, &parentOnly, parentAlias, from, originalConditions, account, args, false, true); err != nil || gap != nil {
			return gap, err
		}
	}
	edge := item.Entity.owner.collection
	gap := readGap{account: account, resource: r.resources[parent.Entity.name].Resource, input: "relation " + edge.name, collection: r.resources[item.Entity.name].Resource}
	checked := parentAlias + "." + ident(edge.checkedAt) + " IS NOT NULL"
	if missing, err := findStaleObservation(ctx, tx, gap, parentAlias, from, conditions, checked, b.args); err != nil || missing != nil {
		return missing, err
	}
	from += " JOIN " + replicaTable(item.Table) + " " + itemAlias + " ON " + joinOn(edge, parentAlias, itemAlias)
	conditions += " AND " + visibleRow(item, itemAlias)
	if gap, err := r.proveRelations(ctx, tx, parent, parentAlias, from, conditions, account, b.args, false, true); err != nil || gap != nil {
		return gap, err
	}
	return r.proveRelations(ctx, tx, item, itemAlias, from, conditions, account, b.args, false, true)
}
