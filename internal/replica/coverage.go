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
// Every completed list also records when it completed and recomputes whether
// the initial load finished, so the flag never waits for detail work.
// The account replica lock comes before the coverage write on every path,
// so a list completion and a detail drain take locks in the same order:
// the account lock, then the coverage row, then the job row.
func (r Resource) ObserveList(ctx context.Context, tx Tx, account string, started time.Time, duration *time.Duration) error {
	if err := lockResource(ctx, tx, account); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_observed_at,lag,last_sync)
 VALUES ($1,$2,$3,$4,statement_timestamp())
 ON CONFLICT (account_id,resource) DO UPDATE SET list_observed_at=excluded.list_observed_at,
 lag=COALESCE(excluded.lag,replica_coverage.lag),
 last_sync=statement_timestamp()
 WHERE replica_coverage.list_observed_at IS NULL OR replica_coverage.list_observed_at < excluded.list_observed_at`, account, r.Name, started, duration)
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
		pending = `EXISTS (SELECT FROM ` + r.Table() + `
 WHERE account_id=$1 AND deleted_at IS NULL AND missed_scans=0 AND ` + PendingListDetail + `)`
	}
	_, err := tx.Exec(ctx, `UPDATE replica_coverage SET initial_load_done=
 (COALESCE(initial_load_done,false) OR (list_observed_at IS NOT NULL AND NOT (`+pending+`)))
 WHERE account_id=$1 AND resource=$2`, account, r.Name)
	return err
}

const PendingListDetail = "list_item IS NOT NULL AND (detail IS NULL OR detail_pending)"

// ListObserved reports whether any list of the resource completed.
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

func (r Resource) ListObserved(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string) (bool, error) {
	var observed time.Time
	err := db.QueryRow(ctx, `SELECT list_observed_at FROM replica_coverage
 WHERE account_id=$1 AND resource=$2`, account, r.Name).Scan(&observed)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return !observed.IsZero(), err
}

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
