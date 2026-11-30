package query

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (p readPlan) extentRoot() *selectorPlan {
	if p.Root.Owner != nil {
		return p.Root.Owner
	}
	return p.Root
}

// Only predicates on the extent row can narrow its observation proof.
func (p readPlan) extentPredicates(account string) []boundPredicate {
	filters := slices.Clone(p.extentRoot().Fixed[account])
	for _, filter := range p.Root.Where {
		if filter.Field.target == p.Root.Owner {
			filters = append(filters, filter)
		}
	}
	return filters
}

func (r *TypedReader) proveExtent(ctx context.Context, tx pgx.Tx, plan readPlan, demand readDemand) ([]readGeneration, *readGap, error) {
	generations := make([]readGeneration, 0, len(plan.AccountIDs))
	now := r.now()
	for _, account := range plan.AccountIDs {
		spec := r.resources[demand.Entity]
		gap := &readGap{account: account, resource: spec.Resource, input: plan.rootInput()}
		args := []any{account}
		root := plan.extentRoot()
		from := spec.Table() + " AS root"
		conditions := "root.account_id=$1"
		if !demand.Whole {
			if root.detailInput != "" {
				gap.input = root.detailInput
			}
			args = append(args, plan.ID)
			conditions += " AND root.olist_id=$2"
			gap.operation, gap.id = demand.Operation, demand.ID
			var fresh bool
			query := "SELECT EXISTS (SELECT FROM " + from + " WHERE " + conditions + " AND " + visibleRow(root, "root") + " AND " + detailFresh(root.Entity, "root", 3, spec.HasDetailStage()) + ")"
			interval := spec.Interval
			if interval == 0 {
				interval = 15 * time.Minute
			}
			if err := tx.QueryRow(ctx, query, account, plan.ID, interval).Scan(&fresh); err != nil || !fresh {
				return nil, gap, err
			}
		} else {
			if spec.ListOperation == "" {
				return nil, nil, invalidArgument(root.Entity.name, "entity", "Select an entity that supports lists.", nil)
			}
			var generation readGeneration
			var observed time.Time
			query := `SELECT list_revision,list_observed_at FROM replica.read_coverage($1,$2)
 WHERE list_revision IS NOT NULL AND list_observed_at IS NOT NULL`
			err := tx.QueryRow(ctx, query, account, spec.Name).Scan(&generation.Revision, &observed)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return nil, nil, err
			}
			if _, fresh := spec.Freshness(now, err == nil, &observed, nil); fresh {
				generation.Observed = observed.UnixMicro()
				conditions += " AND " + listMembership("root", "$2")
				args = append(args, generation.Revision)
			} else {
				window := plan.windowQuery(spec, account)
				if window == nil {
					return nil, gap, nil
				}
				proof, windows, err := r.proveWindows(ctx, tx, account, spec, window, now)
				if err != nil {
					return nil, nil, err
				}
				if len(windows) != 0 {
					gap.windows = windows
					return nil, gap, nil
				}
				generation = readGeneration{Window: proof}
				b := sqlRead{args: args}
				conditions += " AND " + b.windowMembership("root", spec.Name, proof.membership(account))
				args = b.args
			}
			if generation.Window != nil || plan.Root.Owner != nil {
				b := sqlRead{args: args}
				for _, filter := range plan.extentPredicates(account) {
					if filter.Field.observed&detailObservation == 0 {
						conditions += " AND " + b.filter("root."+ident(filter.Field.column), filter)
					}
				}
				args = b.args
			}
			generation.Related, err = r.relationGenerations(ctx, tx, account, plan.Root)
			if err != nil {
				return nil, nil, err
			}
			generations = append(generations, generation)
		}
		conditions += " AND " + visibleRow(root, "root")
		var missing *readGap
		var err error
		if plan.Root.Owner != nil {
			missing, err = r.proveOwnedRows(ctx, tx, plan, from, conditions, account, args)
		} else {
			missing, err = r.proveRelations(ctx, tx, root, "root", from, conditions, account, args, plan.ID > 0, true)
		}
		if err != nil || missing != nil {
			return nil, missing, err
		}
	}
	return generations, nil, nil
}

func (r *TypedReader) relationGenerations(ctx context.Context, tx pgx.Tx, account string, root *selectorPlan) (string, error) {
	resources := make(map[string]struct{})
	var visit func(*selectorPlan)
	visit = func(parent *selectorPlan) {
		for _, include := range parent.relations() {
			child := include.Child
			spec := r.resources[child.Entity.name]
			if spec.ListOperation != "" {
				resources[spec.Name] = struct{}{}
			}
			visit(child)
		}
	}
	visit(root)
	if root.Owner != nil {
		visit(root.Owner)
	}
	if len(resources) == 0 {
		return "", nil
	}
	observations := make([]readGeneration, 0, len(resources))
	for _, name := range slices.Sorted(maps.Keys(resources)) {
		var generation readGeneration
		var observed *time.Time
		sql := `SELECT list_revision,list_observed_at FROM replica.read_coverage($1,$2)
 WHERE list_revision IS NOT NULL`
		err := tx.QueryRow(ctx, sql, account, name).Scan(&generation.Revision, &observed)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		if observed != nil {
			generation.Observed = observed.UnixMicro()
		}
		observations = append(observations, generation)
	}
	body, _ := json.Marshal(observations)
	digest := sha256.Sum256(body)
	return base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

// Check the full extent before applying caller predicates or paging. A stale
// field could both hide a valid row and introduce an invalid row in the page.
func (r *TypedReader) proveRelations(ctx context.Context, tx pgx.Tx, selector *selectorPlan, alias, from, conditions, account string, args []any, knownID, root bool) (*readGap, error) {
	spec := r.resources[selector.Entity.name]
	dimension := selector.dimensionInput != ""
	available := "true"
	if dimension {
		available = alias + ".id IS NOT NULL AND " + visibleRow(selector, alias)
	}
	needsList := selector.Observation&listObservation != 0
	// Known-ID reads already prove the record through its detail load.
	needsList = needsList || !knownID && selector.Observation&listKeyObservation != 0
	if needsList && spec.ListOperation != "" && (!root || knownID) {
		// A known-ID load can prove the detail while leaving list-only fields empty.
		coverage := "replica.read_coverage($1," + fmt.Sprintf("$%d)", len(args)+1)
		predicate := available + " AND EXISTS (SELECT FROM " + coverage + " coverage WHERE coverage.list_observed_at >= statement_timestamp() - " +
			fmt.Sprintf("$%d::interval", len(args)+2) + " AND " + listMembership(alias, "coverage.list_revision") + ")"
		gap := readGap{account: account, resource: spec.Resource, input: selector.listInput, related: dimension}
		if missing, err := findStaleObservation(ctx, tx, gap, alias, from, conditions, predicate, append(args, spec.Name, spec.Interval)); err != nil || missing != nil {
			return missing, err
		}
	} else if dimension {
		gap := readGap{account: account, resource: spec.Resource, input: selector.dimensionInput, related: true}
		if missing, err := findStaleObservation(ctx, tx, gap, alias, from, conditions, available, args); err != nil || missing != nil {
			return missing, err
		}
	}
	fixed := selector.Fixed[account]
	scoped, scopedArgs := conditions, args
	if (dimension || len(selector.Dimensions) != 0) && len(fixed) != 0 {
		b := sqlRead{args: slices.Clone(args)}
		scoped += " AND " + strings.Join(b.accountFilters(fixed, alias), " AND ")
		scopedArgs = b.args
	}

	requiresDetail := selector.Observation&detailObservation != 0
	if knownID && !root {
		// A known-ID read can use the reference identity without loading the target.
		// It still checks the target detail before using its data or relations.
		usesTargetData := func(f fieldDescriptor) bool { return !f.positiveID && f.documentPath == "" }
		requiresDetail = requiresDetail || len(selector.Include) != 0 || slices.ContainsFunc(selector.Fields, func(f fieldReference) bool { return usesTargetData(f.fieldDescriptor) }) ||
			slices.ContainsFunc(selector.Where, func(p boundPredicate) bool { return usesTargetData(p.Field.fieldDescriptor) }) ||
			slices.ContainsFunc(selector.Fixed[account], func(p boundPredicate) bool { return usesTargetData(p.Field.fieldDescriptor) })
	}
	if requiresDetail && spec.Parent.Name == "" && (spec.HasDetailStage() || dimension && spec.ListOperation == "") && !(root && knownID) {
		detailScope, checkArgs := conditions, args
		// A fixed filter from an observed list can exclude a target before
		// the detail is examined. A detail-only filter needs that proof first.
		if dimension && !slices.ContainsFunc(fixed, func(p boundPredicate) bool { return p.Field.observed&detailObservation != 0 }) {
			detailScope, checkArgs = scoped, scopedArgs
		}
		var predicate string
		if knownID || !spec.HasDetailStage() {
			predicate = detailFresh(selector.Entity, alias, len(checkArgs)+1, spec.HasDetailStage())
			checkArgs = append(checkArgs, spec.Interval)
		} else {
			predicate = detailReady(selector.Entity, alias)
		}
		gap := readGap{account: account, operation: spec.Detail.Operation, resource: spec.Resource, input: selector.detailInput, related: dimension}
		if gap.input == "" && knownID && !root {
			if field := slices.IndexFunc(selector.Fields, func(f fieldReference) bool { return !f.positiveID && f.documentPath == "" }); field >= 0 {
				gap.input = "field " + selector.Fields[field].name
			}
		}
		if missing, err := findStaleObservation(ctx, tx, gap, alias, from, detailScope, predicate, checkArgs); err != nil || missing != nil {
			return missing, err
		}
	}
	if selector.dimensionLabel != "" {
		gap := readGap{account: account, resource: spec.Resource, input: selector.dimensionInput, related: true}
		predicate := alias + "." + ident(selector.dimensionLabel) + " IS NOT NULL"
		if missing, err := findStaleObservation(ctx, tx, gap, alias, from, scoped, predicate, scopedArgs); err != nil || missing != nil {
			return missing, err
		}
	}

	for _, relation := range selector.Include {
		// An embedded collection holds a known-ID read and a read that uses it to
		// select or filter rows. A list read answers, because the sweep completes
		// the collection (D0079).
		if edge := relation.Edge; edge.checkedAt != "" && (!edge.embedded || knownID || includeFilters(relation)) {
			// A list read needs the observation to exist: the sweep completes it.
			// A known-ID read and a separately fetched collection take the age check.
			predicate := alias + "." + ident(edge.checkedAt) + " IS NOT NULL"
			checkArgs := append([]any{}, args...)
			if knownID || !edge.embedded {
				interval := spec.Interval
				if !knownID && spec.Detail.Refresh.Interval > 0 {
					interval = spec.Detail.Refresh.Interval
				}
				predicate = alias + "." + ident(edge.checkedAt) + " >= statement_timestamp() - " + fmt.Sprintf("$%d::interval", len(args)+1)
				checkArgs = append(checkArgs, interval)
			}
			gap := readGap{account: account, operation: edge.collectionOperation, resource: spec.Resource, input: "relation " + edge.name}
			if missing, err := findStaleObservation(ctx, tx, gap, alias, from, conditions, predicate, checkArgs); err != nil || missing != nil {
				return missing, err
			}
		}
		child := relation.Child
		next := alias + "_child"
		joined := from + " JOIN " + replicaTable(child.Table) + " " + next + " ON " + joinOn(relation.Edge, alias, next)
		where := conditions + " AND " + visibleRow(child, next)
		if missing, err := r.proveRelations(ctx, tx, child, next, joined, where, account, args, knownID, false); err != nil || missing != nil {
			return missing, err
		}
	}
	for _, relation := range selector.Dimensions {
		child := relation.Child
		next := alias + "_dimension"
		joined := from + " LEFT JOIN " + replicaTable(child.Table) + " " + next + " ON " + joinOn(relation.Edge, alias, next)
		// A populated FK must resolve to an observed target. A NULL FK is
		// an absent reference and requires no target observation.
		scope := scoped + " AND " + alias + "." + ident(relation.Edge.foreignKey) + " IS NOT NULL"
		if missing, err := r.proveRelations(ctx, tx, child, next, joined, scope, account, scopedArgs, knownID, false); err != nil || missing != nil {
			return missing, err
		}
	}

	return nil, nil
}

// includeFilters reports whether an include uses the collection to select or
// filter the parent rows, so its observation must gate the read.
func includeFilters(relation includePlan) bool {
	if relation.Match || len(relation.Child.Where) != 0 {
		return true
	}
	for _, fixed := range relation.Child.Fixed {
		if len(fixed) != 0 {
			return true
		}
	}
	return false
}

func findStaleObservation(ctx context.Context, tx pgx.Tx, gap readGap, alias, from, conditions, predicate string, args []any) (*readGap, error) {
	query := "SELECT COALESCE(" + alias + ".olist_id,0) FROM " + from + " WHERE " + conditions + " AND NOT COALESCE((" + predicate + "),false) LIMIT 1"
	if gap.input == "" {
		gap.input = gap.resource.Name + " read"
	}
	err := tx.QueryRow(ctx, query, args...).Scan(&gap.id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &gap, err
}

// Later full-sweep pages can move a row to a newer scan revision. A list
// update can also discover a row before its upstream position is known.
func listMembership(alias, revision string) string {
	return "(" + alias + ".scan_revision >= " + revision + " OR " + alias + ".list_revision > " + revision + ")"
}

func visibleRow(selector *selectorPlan, alias string) string {
	conditions := []string{"true"}
	if selector.Entity.softDelete {
		conditions = append(conditions, alias+".deleted_at IS NULL")
	}
	if selector.Entity.missedScans {
		conditions = append(conditions, alias+".missed_scans=0")
	}
	return strings.Join(conditions, " AND ")
}

func detailFresh(entity entityDescriptor, alias string, arg int, standalone bool) string {
	if !standalone {
		return alias + ".detail_loaded AND " + alias + ".synced_at >= statement_timestamp() - " + fmt.Sprintf("$%d::interval", arg)
	}
	return detailReady(entity, alias) + " AND " + alias + "." + fmt.Sprintf(detailCurrent, arg)
}

func detailReady(entity entityDescriptor, alias string) string {
	return alias + "." + entity.detailPresent + " AND NOT " + alias + ".detail_pending"
}
