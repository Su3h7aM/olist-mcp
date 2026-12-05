package replica

import "context"

// ListRoute is one list route of a resource. Two list routes need not list the
// same records, so each route has its own observation columns in the resource
// table, its own sweep position and its own publication.
type ListRoute struct {
	// name keys the publication of the route.
	name string
	// The columns of the observation and of its place in a sweep.
	item, revision, scan, position string
}

var (
	// PrimaryRoute is the list operation of a resource.
	PrimaryRoute = ListRoute{item: "list_item", revision: "list_revision", scan: "scan_revision", position: "list_position"}
	// AlternateRoute is the alternate list operation of a resource.
	AlternateRoute = ListRoute{name: "alternate", item: "alternate_list_item", revision: "alternate_list_revision",
		scan: "alternate_scan_revision", position: "alternate_list_position"}
)

// Name identifies the publication of the route in the replica.
func (route ListRoute) Name() string { return route.name }

// ListRoute returns the route that a list operation of the resource reads.
func (spec ResourceSpec) ListRoute(operation string) ListRoute {
	if operation != "" && operation == spec.AlternateListOperation {
		return AlternateRoute
	}
	return PrimaryRoute
}

// ListRoutes returns every route that a sweep of the resource reads.
func (spec ResourceSpec) ListRoutes() []ListRoute {
	if spec.AlternateListOperation == "" {
		return []ListRoute{PrimaryRoute}
	}
	return []ListRoute{PrimaryRoute, AlternateRoute}
}

// HasAlternateList reports whether two list routes supply the resource.
func (r Resource) HasAlternateList() bool { return r.spec().AlternateListOperation != "" }

// publishRoute records the freshness and the learned order of one publication of
// a resource with two list routes. The coverage of the resource cannot hold them.
func (r Resource) publishRoute(ctx context.Context, tx Tx, account string, route ListRoute, revision int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO replica_list_routes (account_id,resource,route,list_revision,list_observed_at,list_order)
 VALUES ($1,$2,$3,$4,statement_timestamp(),replica.list_observation_order($1,$2,$3))
 ON CONFLICT (account_id,resource,route) DO UPDATE SET list_revision=excluded.list_revision,
 list_observed_at=excluded.list_observed_at,list_order=excluded.list_order`, account, r.Name, route.name, revision)
	return err
}

// withdrawRoute removes a publication that a sweep could not read, so that the
// reads of its route go to Olist.
func (r Resource) withdrawRoute(ctx context.Context, tx Tx, account string, route ListRoute, revision int64) error {
	if _, err := tx.Exec(ctx, `DELETE FROM `+PublishedListTable+`
 WHERE account_id=$1 AND table_name=$2 AND route=$3 AND list_revision<=$4`, account, r.Name, route.name, revision); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `DELETE FROM replica_list_routes
 WHERE account_id=$1 AND resource=$2 AND route=$3 AND list_revision<=$4`, account, r.Name, route.name, revision)
	return err
}
