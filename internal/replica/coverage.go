package replica

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Resource is a resource that the sync keeps in the replica, with one row per
// account in replica_coverage.
type Resource struct {
	// Name identifies the resource in its coverage rows.
	Name string
	// Label names the resource to a person. Every page and message that names
	// a resource in words uses it.
	Label string
	// Interval is the normal time between two sync cycles.
	Interval time.Duration
}

// SyncedResources lists every resource that the sync keeps.
func SyncedResources() []Resource {
	var resources []Resource
	for _, spec := range registry {
		if spec.ListOperation != "" {
			resources = append(resources, spec.Resource)
		}
	}
	return resources
}

// HasDetailStage reports whether the scheduled list is followed by detail loads.
func (r Resource) HasDetailStage() bool {
	spec, ok := ResourceByName(r.Name)
	return ok && spec.Detail.Store != nil
}

func (r Resource) SyncFailure() string {
	if r.Name == Orders.Name {
		return CoverageSyncFailed
	}
	return "sync failed"
}

// SyncedResource returns the resource with this coverage name, or a zero Resource.
func SyncedResource(name string) Resource {
	for _, resource := range SyncedResources() {
		if resource.Name == name {
			return resource
		}
	}
	return Resource{}
}

// Freshness gives the age of the last complete list observation.
func (r Resource) Freshness(now time.Time, observedAt *time.Time) (time.Duration, bool) {
	if observedAt == nil {
		return 0, false
	}
	age := max(now.Sub(*observedAt), 0)
	return age, r.Interval > 0 && age <= r.Interval
}

// ListPublished reports whether a complete list observation is available.
func (r Resource) ListPublished(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string) (bool, error) {
	var published bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica_coverage
 WHERE account_id=$1 AND resource=$2 AND list_revision IS NOT NULL AND list_observed_at IS NOT NULL)`, account, r.Name).Scan(&published)
	return published, err
}

// ObserveList records completion on the database clock under the account lock.
// Only a scheduled list measures its duration.
func (r Resource) ObserveList(ctx context.Context, tx Tx, account string, duration *time.Duration) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE replica_coverage SET list_observed_at=statement_timestamp(),lag=COALESCE($3,lag)
 WHERE account_id=$1 AND resource=$2 AND list_revision IS NOT NULL`, account, r.Name, duration)
	if err != nil {
		return err
	}
	return r.RefreshLoadState(ctx, tx, account)
}

// RefreshLoadState recomputes whether the initial load finished: a complete
// list was observed and no listed detail is pending. The list job calls it
// with every completed list through ObserveList, and the detail job calls it
// when its queue drains. One predicate in one place, for every resource.
// The flag updates in the same transaction as the pending-state changes it
// reads, under the account replica lock shared with every store path, so a
// concurrent store and a flag recompute never interleave.
//
// initial_load_done is monotonic: it becomes true once, at the first complete
// list observed with no detail pending, and never goes back to false; later
// lists only store rows, they cannot unset it. Before it is true, the flag is
// computed at completion and drain time from the pending rows stored in the
// same transaction, so a list page that adds pending work cannot set it early.
func (r Resource) RefreshLoadState(ctx context.Context, tx Tx, account string) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	pending := "false"
	if r.HasDetailStage() {
		pending = `EXISTS (SELECT FROM ` + r.Table() + ` AS detail_row
 WHERE account_id=$1 AND deleted_at IS NULL AND missed_scans=0 AND ` + PendingListDetail + `
 AND NOT EXISTS (SELECT FROM replica_row_failures f WHERE f.account_id=detail_row.account_id
 AND f.resource=$2 AND f.olist_id=detail_row.olist_id AND f.retry_at>statement_timestamp()))`
	}
	_, err := tx.Exec(ctx, `UPDATE replica_coverage SET initial_load_done=
 (COALESCE(initial_load_done,false) OR (list_observed_at IS NOT NULL AND NOT (`+pending+`)))
 WHERE account_id=$1 AND resource=$2`, account, r.Name)
	return err
}

const PendingListDetail = "list_item IS NOT NULL AND (detail IS NULL OR detail_pending)"

// LoadDone reports whether the initial load finished: a complete list was
// observed and no listed detail is pending.
func (r Resource) LoadDone(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string) (bool, error) {
	var done bool
	err := db.QueryRow(ctx, `SELECT COALESCE(initial_load_done,false) FROM replica_coverage
 WHERE account_id=$1 AND resource=$2`, account, r.Name).Scan(&done)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return done, err
}

// The values of replica_coverage.last_error. The column holds only these fixed
// texts, so that no upstream data reaches it.
const (
	CoverageSyncFailed            = "order sync failed"
	CoverageAuthorizationRequired = "authorization required"
)
