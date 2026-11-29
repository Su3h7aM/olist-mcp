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
	// tableName is the unqualified SQL table name.
	tableName string
	// Label names the resource to a person. Every page and message that names
	// a resource in words uses it.
	Label string
	// Interval is the normal time between two sync cycles.
	Interval time.Duration
}

// Orders is the order list with the order details.
var Orders = Resource{Name: "pedido", tableName: "orders", Label: "Orders", Interval: 15 * time.Minute}

// Receivables covers the receivable list and details.
var Receivables = Resource{Name: "conta_receber", tableName: "receivables", Label: "Receivables", Interval: 15 * time.Minute}

// Payables covers the payable list and details.
var Payables = Resource{Name: "conta_pagar", tableName: "payables", Label: "Payables", Interval: 15 * time.Minute}

// Contacts and Products cover their standalone lists and details.
var (
	Contacts = Resource{Name: "contato", tableName: "contacts", Label: "Contacts", Interval: 15 * time.Minute}
	Products = Resource{Name: "produto", tableName: "products", Label: "Products", Interval: 15 * time.Minute}
)

// SyncedResources lists every resource that the sync keeps.
func SyncedResources() []Resource {
	return []Resource{Orders, Receivables, Contacts, Products, Payables}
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

// Freshness gives the age of the last complete data and whether it is current.
func (r Resource) Freshness(now time.Time, loaded bool, lastSync *time.Time, lag *time.Duration) (time.Duration, bool) {
	if lastSync == nil {
		return 0, false
	}
	age := max(now.Sub(*lastSync), 0)
	if lag != nil {
		age += *lag
	}
	return age, loaded && r.Interval > 0 && age <= 2*r.Interval
}

func (r Resource) ObserveList(ctx context.Context, tx Tx, account string, started time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO replica_coverage (account_id,resource,list_observed_at) VALUES ($1,$2,$3)
 ON CONFLICT (account_id,resource) DO UPDATE SET list_observed_at=GREATEST(replica_coverage.list_observed_at,excluded.list_observed_at)`, account, r.Name, started)
	return err
}

const PendingListDetail = "list_item IS NOT NULL AND (detail IS NULL OR detail_pending)"

func (r Resource) DetailsReady(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, account string) (bool, error) {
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
