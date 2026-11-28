package replica

import "time"

// Resource is a resource that the sync keeps in the replica, with one row per
// account in replica_coverage.
type Resource struct {
	// Name identifies the resource in its coverage rows.
	Name string
	// Interval is the normal time between two sync cycles.
	Interval time.Duration
}

// Orders is the order list with the order details.
var Orders = Resource{Name: "pedido", Interval: 15 * time.Minute}

// SyncedResources lists every resource that the sync keeps.
func SyncedResources() []Resource { return []Resource{Orders} }

// The values of replica_coverage.last_error. The column holds only these fixed
// texts, so that no upstream data reaches it.
const (
	CoverageSyncFailed            = "order sync failed"
	CoverageAuthorizationRequired = "authorization required"
)
