package replica

import "time"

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

// Orders is the order list with the order details.
var Orders = Resource{Name: "pedido", Label: "Orders", Interval: 15 * time.Minute}

// Receivables covers the receivable list and details.
var Receivables = Resource{Name: "conta_receber", Label: "Receivables", Interval: 15 * time.Minute}

// Payables covers the payable list and details.
var Payables = Resource{Name: "conta_pagar", Label: "Payables", Interval: 15 * time.Minute}

// Contacts and Products cover their standalone lists and details.
var (
	Contacts = Resource{Name: "contato", Label: "Contacts", Interval: 15 * time.Minute}
	Products = Resource{Name: "produto", Label: "Products", Interval: 15 * time.Minute}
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

// The values of replica_coverage.last_error. The column holds only these fixed
// texts, so that no upstream data reaches it.
const (
	CoverageSyncFailed            = "order sync failed"
	CoverageAuthorizationRequired = "authorization required"
)
