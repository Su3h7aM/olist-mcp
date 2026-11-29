package replica

import (
	"context"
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

// Freshness gives the age of the last complete observation and whether it is current.
func (r Resource) Freshness(now time.Time, loaded bool, lastSync *time.Time, lag *time.Duration) (time.Duration, bool) {
	if lastSync == nil {
		return 0, false
	}
	age := max(now.Sub(*lastSync), 0)
	if lag != nil {
		age += *lag
	}
	return age, loaded && r.Interval > 0 && age <= r.Interval
}

// ObserveList advances coverage. Only a scheduled list measures job duration.
func (r Resource) ObserveList(ctx context.Context, tx Tx, account string, started time.Time, duration *time.Duration) error {
	_, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_observed_at,lag)
 VALUES ($1,$2,$3,$4)
 ON CONFLICT (account_id,resource) DO UPDATE SET list_observed_at=excluded.list_observed_at,
 lag=COALESCE(excluded.lag,replica_coverage.lag)
 WHERE replica_coverage.list_observed_at IS NULL OR replica_coverage.list_observed_at < excluded.list_observed_at`, account, r.Name, started, duration)
	return err
}

const PendingListDetail = "list_item IS NOT NULL AND (detail IS NULL OR detail_pending)"

func (r Resource) DetailsReady(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string) (bool, error) {
	if !r.HasDetailStage() {
		return true, nil
	}
	var ready bool
	err := db.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM `+r.Table()+`
 WHERE account_id=$1 AND deleted_at IS NULL AND missed_scans=0 AND `+PendingListDetail+`)`, account).Scan(&ready)
	return ready, err
}

// The values of replica_coverage.last_error. The column holds only these fixed
// texts, so that no upstream data reaches it.
const (
	CoverageSyncFailed            = "order sync failed"
	CoverageAuthorizationRequired = "authorization required"
)
