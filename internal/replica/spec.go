package replica

import (
	"context"
	"slices"
	"time"
)

// ResourceSpec links a replica table to the operations that load it. A resource
// with no list operation is loaded through its parent or as a dependency.
type ResourceSpec struct {
	Resource
	Parent    Resource
	Relations []ResourceRelation
	Reference bool
	// Singleton marks a resource with one record per account, Olist ID 1.
	Singleton     bool
	ListOperation string
	// Alternate operations observe the same kind of record. A sweep reads both
	// lists, each list has its own publication, and only a detail that both
	// routes do not find proves that a record is gone.
	AlternateListOperation   string
	AlternateDetailOperation string
	// PartitionFilter is a required enum filter. A sweep covers every enum value.
	PartitionFilter    string
	Unpaginated        bool
	UpdateFilter       string
	UpdateLayout       string
	DecodePage         func([]byte, int64, int64) (ListPage, error)
	StorePage          func(context.Context, Tx, string, ListPage, int64, int64, bool) error
	StoreAlternatePage func(context.Context, Tx, string, ListPage, int64, int64, bool) error
	// StoreParentPage stores one page of a list whose route names its parent.
	StoreParentPage func(context.Context, Tx, string, int64, int64, ListPage, bool) error
	Detail          DetailPolicy
	// Collections are the owned collections that a response of this resource
	// carries. A collection without a declaration has no observation (D0079).
	Collections        []Collection
	typedFields        []typedField
	listReferencePaths map[string]string
	// ChildOperations are the routes of a child whose identity is the parent
	// ID. The sync fills the rows from the parent response, so it schedules no
	// job for them; the registry records them for the parity test.
	ChildOperations        []string
	MarkerOperation        string
	StoreMarkers           func(context.Context, Tx, string, int64, int64, []byte) error
	onReferenceDetail      referenceObservation
	mergeReferencePayloads bool
}

// RefreshesDetails reports whether the sync checks the age of stored details.
func (s ResourceSpec) RefreshesDetails() bool {
	return s.Detail.Store != nil && s.Cadence.DetailRound > 0
}

// StoresRaw reports whether the table keeps its record in raw. A resource with
// a list route keeps each observation once: the list in list_item, the detail in
// detail, and in reference_item what the row holds beyond them, such as the
// embedded reference that created it. A new list or detail replaces
// reference_item as it replaced the whole record. A resource without a list
// route is a child or a lookup that only another response carries, and raw is
// its only JSON copy.
func (s ResourceSpec) StoresRaw() bool { return s.ListOperation == "" }

// ResourceRelation describes a foreign key to the target resource's id.
type ResourceRelation struct {
	Column string
	Target Resource
}

// Collection describes an owned collection of a parent response (D0073): the
// child table that holds its rows, the reviewed relation name that prefixes its
// observation columns, and what an absent field means (D0079).
type Collection struct {
	Child Resource
	// Column is the reviewed relation name of the child ("items", "kit").
	Column string
	// AbsentEmpty marks an absent field as a complete empty collection. Only the
	// contract or a live capture can prove that; the default is no observation.
	AbsentEmpty bool
	// IDIsData marks an id in the payload as an optional value of a positional row.
	IDIsData bool
}

// ObservationColumn names one bookkeeping column of the collection.
func (c Collection) ObservationColumn(suffix string) string { return c.Column + "_" + suffix }

type payloadRelation struct {
	ResourceRelation
	path string
	list bool
}

func payloadListReferencePaths(refs ...payloadRelation) map[string]string {
	paths := make(map[string]string, len(refs))
	for _, ref := range refs {
		if ref.list {
			paths[ref.Column] = ref.path
		}
	}
	return paths
}

// ChildStore replaces a complete child collection under one parent. The parent
// revision fences a child observation that started before a newer parent write.
type ChildStore func(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64, body []byte) error

// DetailPolicy describes which detail to fetch and how to apply its observation.
// A detail operation without a store function is fetched only as a dependency.
type DetailPolicy struct {
	Operation        string
	UpdateField      string
	PendingPredicate string
	// PendingDate names a stored date expression that orders pending details.
	PendingDate                 string
	MissingFields, MissingGuard string
	Dependencies                func([]byte) ([]Dependency, error)
	Children                    []string
	Store                       func(context.Context, Tx, string, int64, int64, []byte) error
	StoreChild                  ChildStore
	// EmptyOnNoContent applies only to an endpoint that uses HTTP 204 for an empty collection.
	EmptyOnNoContent bool
	Related          func(int64, []byte) ([]RelatedRead, error)
	StoreRelated     func(context.Context, Tx, string, int64, int64, RelatedRead, int64, []byte) error
	// RefreshClearsMarkers lets a rolling check invalidate on-demand markers.
	RefreshClearsMarkers bool
	// Window marks a child list that the contract reads in a date range. The
	// route returns only the most recent records without one, so a row outside
	// the range can never be reconciled.
	Window *ChildWindow
}

// ChildWindow describes a child list that the contract reads in a date range.
// The sync reads the whole history from Start until one collection has
// completed, and the Recent range after that. Only a row inside the range that a
// complete collection covered can be retired.
type ChildWindow struct {
	StartParameter, EndParameter string
	// Marker names the parent columns that prove one whole-history collection:
	// <Marker>_checked_at and <Marker>_revision.
	Marker string
	// Start is the reviewed beginning of the history, as a calendar date.
	Start string
	// Recent is the range that a later observation reads again.
	Recent time.Duration
	// Margin is how many days the request reaches beyond the window on each
	// side. It makes every day of the window fully inside the request, because a
	// day on the request edge can be a partial answer (a time zone or a day edge),
	// so the window's own bounds are safe to retire. A day that only the margin
	// reaches is read and never retired.
	//
	// Limitation for V1: a sync that is late by more than Margin days can give a
	// movement at the window's lower edge only one missed observation, and the
	// row then stays in the replica. Nothing is lost; a retirement range that is
	// kept until two complete observations would remove this (issue 0102).
	Margin int
	// Store replaces the collection of one window with the bounds of the
	// observation: the request that was sent and the window it covers. A row is
	// retired only when its date is inside the window, bounds included, so a day
	// that only the margin reaches is read and never retired.
	Store func(ctx context.Context, tx Tx, account string, parentID, parentRevision, revision int64, bounds WindowRange, body []byte) error
}

// WindowRange holds the bounds of one observation of a windowed collection: the
// request that was sent, which reaches Margin days past the window, and the
// window itself, whose boundary days are never retired.
type WindowRange struct {
	From, To             string
	RetireFrom, RetireTo string
}

// Range returns the window of one observation, in the business time zone: the
// history from Start, or the recent range.
func (w ChildWindow) Range(now time.Time, backfilled bool) (from, to string) {
	local := now.In(brasilia)
	from = w.Start
	if backfilled {
		from = local.Add(-w.Recent).Format(time.DateOnly)
	}
	return from, local.AddDate(0, 0, 1).Format(time.DateOnly)
}

// Request returns the range that one request carries: the window widened by
// Margin days on each side. A day on a window boundary is then strictly inside
// the request of this cycle and of the next ones, so a row on it still reaches
// its two missed observations before the window moves past the day. The widened
// range only fetches: the tombstone stays inside the window.
func (w ChildWindow) Request(now time.Time, backfilled bool) (from, to string) {
	from, to = w.Range(now, backfilled)
	if w.Margin <= 0 {
		return from, to
	}
	start, startErr := time.Parse(time.DateOnly, from)
	end, endErr := time.Parse(time.DateOnly, to)
	if startErr != nil || endErr != nil {
		return from, to
	}
	return start.AddDate(0, 0, -w.Margin).Format(time.DateOnly), end.AddDate(0, 0, w.Margin).Format(time.DateOnly)
}

// DetailOrder gives the order in which details are fetched. Pending details go
// newest first: dates before missing dates, and the ID breaks ties. A rolling
// refresh takes the oldest check first, with no other priority: a record that
// could keep a fixed first place would starve the records behind it.
func (p DetailPolicy) DetailOrder(rolling bool) string {
	if rolling {
		return "detail_checked_at ASC NULLS FIRST,olist_id DESC"
	}
	if p.PendingDate != "" {
		return p.PendingDate + " DESC NULLS LAST,olist_id DESC"
	}
	return "olist_id DESC"
}

// RelatedRead loads a response whose identity depends on a parent detail.
type RelatedRead struct {
	Operation string
	PathIDs   map[string]int64
	// Resource names the resource that the route reads. A refusal of the route
	// is recorded on its coverage.
	Resource string
}

const (
	updateFilter  = "dataAtualizacao"
	detailPending = "detail_pending"
	issueDate     = "issue_date"
	updatedAt     = "olist_updated_at"
	recordDate    = "date"
	createdAt     = "created_at"
)

const (
	OrdersName   = "orders"
	ContactsName = "contacts"
	ProductsName = "products"
)

var registry []ResourceSpec

func init() {
	registry = []ResourceSpec{orderSpec(), receivableSpec(), contactSpec(), productSpec(), payableSpec(), orderItemSpec(), sellerSpec(), depositSpec()}
	// A group can change the entries before it, so each one runs in turn.
	for _, group := range []func() []ResourceSpec{
		invoiceSpecs, accountSpecs, cashSpecs, serviceOrderSpecs, quoteSpecs, purchaseOrderSpecs, lookupSpecs,
		brandSpecs, contactChildSpecs, receiptSpecs, crmSpecs, shipmentSpecs, productChildSpecs, stockSpecs,
		priceListSpecs, pickingSpecs,
	} {
		registry = append(registry, group()...)
	}
	registerMarkerCollections()
	registry = append(registry, integratedPaymentSpecs()...)
}

func Registry() []ResourceSpec {
	specs := slices.Clone(registry)
	for i := range specs {
		specs[i].Relations = slices.Clone(specs[i].Relations)
	}
	return specs
}

// ResourceByName looks up a resource by its persistent identifier.
func ResourceByName(name string) (ResourceSpec, bool) {
	for _, spec := range registry {
		if spec.Name == name {
			spec.Relations = slices.Clone(spec.Relations)
			return spec, true
		}
	}
	return ResourceSpec{}, false
}

// ClearCollectionsSQL returns the assignments that end the observation of every
// owned collection of a row that a sweep tombstones. missed_scans is the value
// before the update, so a row that this sweep does not tombstone keeps its
// observation (D0079).
func (spec ResourceSpec) ClearCollectionsSQL() string {
	return spec.clearCollectionsSQL("missed_scans>=1")
}

func (spec ResourceSpec) clearCollectionsSQL(condition string) string {
	var assignments string
	for _, collection := range spec.Collections {
		for _, suffix := range []string{"checked_at", "revision"} {
			column := collection.ObservationColumn(suffix)
			assignments += "," + column + "=CASE WHEN " + condition + " THEN NULL ELSE " + column + " END"
		}
	}
	return assignments
}

// Collection returns the declared owned collection that holds the rows of a child.
func (spec ResourceSpec) Collection(child Resource) (Collection, bool) {
	for _, collection := range spec.Collections {
		if collection.Child == child {
			return collection, true
		}
	}
	return Collection{}, false
}

// collectionNamed returns the declared owned collection of a relation name.
func (spec ResourceSpec) collectionNamed(column string) (Collection, bool) {
	for _, collection := range spec.Collections {
		if collection.Column == column {
			return collection, true
		}
	}
	return Collection{}, false
}

// ParentColumn returns the column that names the parent of a child resource.
func (spec ResourceSpec) ParentColumn() (string, bool) {
	for _, relation := range spec.Relations {
		if spec.Parent.Name != "" && relation.Target == spec.Parent {
			return relation.Column, true
		}
	}
	return "", false
}

// TableName returns the unqualified English SQL table name.
func (r Resource) TableName() string { return r.Name }
