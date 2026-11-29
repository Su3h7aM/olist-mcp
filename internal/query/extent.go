package query

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (r *TypedReader) proveExtent(ctx context.Context, tx pgx.Tx, plan readPlan) ([]readGeneration, *readGap, error) {
	generations := make([]readGeneration, 0, len(plan.AccountIDs))
	for _, account := range plan.AccountIDs {
		spec := r.resources[plan.Root.Entity.name]
		gap := &readGap{account: account, resource: spec.Resource}
		args := []any{account}
		root := plan.Root
		from := spec.Table() + " AS root"
		conditions := "root.account_id=$1"
		if plan.ID > 0 {
			args = append(args, plan.ID)
			conditions += " AND root.olist_id=$2"
			gap.operation, gap.id = spec.Detail.Operation, plan.ID
			var fresh bool
			query := "SELECT EXISTS (SELECT FROM " + from + " WHERE " + conditions + " AND " + visibleRow(root, "root") + " AND " + detailFresh("root", 3) + ")"
			if err := tx.QueryRow(ctx, query, account, plan.ID, spec.Interval).Scan(&fresh); err != nil || !fresh {
				return nil, gap, err
			}
		} else {
			if spec.ListOperation == "" {
				return nil, nil, invalidReadSelection
			}
			var generation readGeneration
			var observed time.Time
			query := `SELECT s.revision,c.list_observed_at FROM ` + spec.ScanTable() + ` s
 JOIN LATERAL replica.read_coverage(s.account_id,$2) c ON c.list_observed_at IS NOT NULL
 WHERE s.account_id=$1 AND s.ready`
			err := tx.QueryRow(ctx, query, account, spec.Name).Scan(&generation.Revision, &observed)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, gap, nil
			}
			if err != nil {
				return nil, nil, err
			}
			if _, fresh := spec.Freshness(time.Now(), true, &observed, nil); !fresh {
				return nil, gap, nil
			}
			generation.Observed = observed.UnixMicro()
			generations = append(generations, generation)
			conditions += " AND root.scan_revision=$2"
			args = append(args, generation.Revision)
		}
		conditions += " AND " + visibleRow(root, "root")
		if missing, err := r.proveRelations(ctx, tx, root, "root", from, conditions, account, args, plan.ID > 0, true); err != nil || missing != nil {
			return nil, missing, err
		}
	}
	return generations, nil, nil
}

// Check the full extent before applying caller predicates or paging. A stale
// field could both hide a valid row and introduce an invalid row in the page.
func (r *TypedReader) proveRelations(ctx context.Context, tx pgx.Tx, selector *selectorPlan, alias, from, conditions, account string, args []any, knownID, root bool) (*readGap, error) {
	spec := r.resources[selector.Entity.name]
	requiresDetail := selector.Observation&detailObservation != 0 || !root
	if requiresDetail && spec.HasDetailStage() && !(root && knownID) {
		predicate := detailFresh(alias, len(args)+1)
		var id int64
		query := "SELECT " + alias + ".olist_id FROM " + from + " WHERE " + conditions + " AND NOT COALESCE((" + predicate + "),false) LIMIT 1"
		err := tx.QueryRow(ctx, query, append(args, spec.Interval)...).Scan(&id)
		if err == nil {
			return &readGap{account: account, operation: spec.Detail.Operation, resource: spec.Resource, id: id}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	for _, relation := range selector.Include {
		child := relation.Child
		next := alias + "_child"
		joined := from + " JOIN " + replicaTable(child.Table) + " " + next + " ON " + joinOn(relation.Edge, alias, next)
		where := conditions + " AND " + visibleRow(child, next)
		if missing, err := r.proveRelations(ctx, tx, child, next, joined, where, account, args, knownID, false); err != nil || missing != nil {
			return missing, err
		}
	}
	return nil, nil
}

func visibleRow(selector *selectorPlan, alias string) string {
	condition := alias + ".deleted_at IS NULL"
	if selector.Entity.listOperation != "" {
		condition += " AND " + alias + ".missed_scans=0"
	}
	return condition
}

func detailFresh(alias string, arg int) string {
	return strings.Join([]string{alias + ".detail IS NOT NULL", "NOT " + alias + ".detail_pending", alias + "." + fmt.Sprintf(detailCurrent, arg)}, " AND ")
}
