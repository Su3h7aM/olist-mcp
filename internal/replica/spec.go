package replica

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica/decoded"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// KeyKind says what identifies a row of a table.
type KeyKind int

const (
	// KeyOlistID is one row for each Olist identity.
	KeyOlistID KeyKind = iota
	// KeySingleton is one record for each account, with Olist ID 1.
	KeySingleton
	// KeyPosition is a row that its position in the parent identifies.
	KeyPosition
	// KeyLink is a membership that both of its ends identify.
	KeyLink
)

// Table describes one replica table and the operations that load it. A resource
// with no list operation is loaded through its parent or as a dependency.
type Table struct {
	Resource
	Key       KeyKind
	Parent    Resource
	Relations []ResourceRelation
	Reference bool
	// Singleton is set from Key for the callers of the registry.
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
	StorePage          PageStore
	StoreAlternatePage PageStore
	// StoreParentPage stores one page of a list whose route names its parent.
	StoreParentPage func(context.Context, Tx, string, int64, int64, ListPage, bool) error
	Detail          DetailPolicy
	// Collections are the owned collections that a response of this resource
	// carries. A collection without a column has no observation (D0079).
	Collections []Collection
	// ChildOperations are the routes of a child whose identity is the parent
	// ID. The sync fills the rows from the parent response, so it schedules no
	// job for them; the registry records them for the parity test.
	ChildOperations []string
	MarkerOperation string
	StoreMarkers    BodyStore

	typedFields        []typedField
	listReferencePaths map[string]string
	// doc is the store of a table that has both a list and a detail shape.
	doc *document
	// hook stores what the declarations cannot, once the row holds an observation.
	hook Hook
	// stored runs for each record that the reference store applied, also an
	// embedded one. onRecord applies the declarations to each stored detail.
	stored   Hook
	onRecord bool
	// swept runs for each item of a list page, whether or not the row took it.
	swept Hook
	// held says which rows an item of a list page can write its declarations to.
	held holdRule
	// required resolves the columns that the first insert of a listed row needs.
	required *requiredLink
	// identify reads the Olist identity of one list item.
	identify func([]byte) (int64, error)
	// rows tunes the positional writer of a KeyPosition table.
	rows rowOpt
	// invalid describes a positional row that cannot be read.
	invalid                error
	mergeReferencePayloads bool
	statements             *sync.Map
}

// ResourceSpec is a copy of one table descriptor, as the registry hands it out.
type ResourceSpec = Table

type (
	// PageStore stores one list page: the revision of the read and the revision of
	// its sweep, or zero. The flag marks a list of changes only.
	PageStore func(context.Context, Tx, string, ListPage, int64, int64, bool) error
	// BodyStore stores one response about the record with this Olist ID.
	BodyStore func(context.Context, Tx, string, int64, int64, []byte) error
	// Hook stores what the declarations of a table cannot express.
	Hook func(context.Context, Tx, record) error
)

// record is one observation of one row.
type record struct {
	account string
	// id is the Olist identity, row the local key and revision the observation.
	id, row, revision int64
	body              []byte
	item              fields
	detail            bool
	// linkable is false when a newer embedded identity owns the links of the row.
	linkable bool
	// stored and unchecked describe the row that a list item found.
	stored    int64
	unchecked bool
}

// compiled builds one statement of the table once.
func (t *Table) compiled(key string, build func() string) string {
	if statement, ok := t.statements.Load(key); ok {
		return statement.(string)
	}
	statement, _ := t.statements.LoadOrStore(key, build())
	return statement.(string)
}

func (t *Table) registered() error {
	if t.statements == nil {
		return telemetry.NewCause("resource is not registered")
	}
	return nil
}

func (t *Table) invalidRow() error {
	if t.invalid != nil {
		return t.invalid
	}
	return errChildEntry
}

// RefreshesDetails reports whether the sync checks the age of stored details.
func (t Table) RefreshesDetails() bool {
	return t.Detail.Store != nil && t.Cadence.DetailRound > 0
}

// StoresRaw reports whether the table keeps its record in raw. A resource with
// a list route keeps each observation once: the list in list_item, the detail in
// detail, and in reference_item what the row holds beyond them, such as the
// embedded reference that created it. A new list or detail replaces
// reference_item as it replaced the whole record. A resource without a list
// route is a child or a lookup that only another response carries, and raw is
// its only JSON copy.
func (t Table) StoresRaw() bool { return t.ListOperation == "" }

// ResourceRelation is a foreign key to the id of the target resource, and the
// keys that carry it in a list item and in a detail.
type ResourceRelation struct {
	Column string
	Target Resource
	// list and detail are comma-separated key chains, where "a|b" tries a, then
	// b. An empty chain means that the response does not carry the reference.
	list, detail string
	// optionalList and optionalDetail tolerate a summary that holds no identity:
	// such a reference names no row and keeps the stored key.
	optionalList, optionalDetail bool
	// placeholder creates the row of a document that is not replicated yet.
	placeholder bool
	// nameOnly keeps a document summary from replacing the fields of a contact.
	nameOnly bool
	// catalogue names a product or a service; the service column follows it.
	catalogue bool
	// unlisted marks a list key that the contract does not document.
	unlisted bool
	// read replaces the lookup by key.
	read func(fields) (decoded.Reference, error)
}

// rel declares a relation whose column a hook or another table writes.
func rel(column string, target Resource) ResourceRelation {
	return ResourceRelation{Column: column, Target: target}
}

// ref declares a reference that a list item and a detail carry under one key.
func ref(column string, target Resource, path string) ResourceRelation {
	return ResourceRelation{Column: column, Target: target, list: path, detail: path}
}

// detailRef declares a reference that only the detail carries.
func detailRef(column string, target Resource, path string) ResourceRelation {
	return ResourceRelation{Column: column, Target: target, detail: path}
}

// catalogueRefs declares the pair of columns that name a product or a service.
func catalogueRefs(path string) []ResourceRelation {
	return []ResourceRelation{
		{Column: catalogueColumns[0], Target: Products, detail: path, catalogue: true},
		rel(catalogueColumns[1], Services),
	}
}

func relations(parent ResourceRelation, groups ...[]ResourceRelation) []ResourceRelation {
	return append([]ResourceRelation{parent}, slices.Concat(groups...)...)
}

func (r ResourceRelation) at(detail string) ResourceRelation { r.detail = detail; return r }
func (r ResourceRelation) optional() ResourceRelation {
	r.optionalList, r.optionalDetail = true, true
	return r
}
func (r ResourceRelation) optionalInList() ResourceRelation {
	r.optionalList = true
	return r
}
func (r ResourceRelation) undocumented() ResourceRelation { r.unlisted = true; return r }
func (r ResourceRelation) placeholding() ResourceRelation { r.placeholder = true; return r }
func (r ResourceRelation) asName() ResourceRelation       { r.nameOnly = true; return r }
func (r ResourceRelation) readBy(read func(fields) (decoded.Reference, error)) ResourceRelation {
	r.read = read
	return r
}

func (r ResourceRelation) path(detail bool) string {
	if detail {
		return r.detail
	}
	return r.list
}

// value reads the reference of a list item or of a detail.
func (r ResourceRelation) value(item fields, detail bool) (decoded.Reference, error) {
	switch {
	case r.read != nil:
		return r.read(item)
	case detail && r.optionalDetail, !detail && r.optionalList:
		return olistReferenceOptional(rawAt(item, r.path(detail)))
	}
	return olistReference(rawAt(item, r.path(detail)))
}

// rawAt returns the value under a key chain; "a|b" tries the chain a, then b.
func rawAt(item fields, path string) json.RawMessage {
	for chain := range strings.SplitSeq(path, "|") {
		node, key := item, chain
		for head, tail, nested := strings.Cut(key, ","); nested; head, tail, nested = strings.Cut(tail, ",") {
			node, key = node.nested(head), tail
		}
		if raw := node[key]; raw != nil {
			return raw
		}
	}
	return nil
}

// Collection describes an owned collection of a parent response (D0073): the
// child table that holds its rows, the reviewed relation name that prefixes its
// observation columns, and what an absent field means (D0079).
type Collection struct {
	Child Resource
	// Column is the reviewed relation name of the child ("items", "kit"). A
	// collection without one has no observation columns.
	Column string
	// AbsentEmpty marks an absent field as a complete empty collection. Only the
	// contract or a live capture can prove that; the default is no observation.
	AbsentEmpty bool
	// IDIsData marks an id in the payload as an optional value of a positional row.
	IDIsData bool
	// path is the key chain of the rows. A collection without one is stored by
	// its own route or by a hook.
	path string
	// strict accepts only an array; otherwise one object also reads as one row.
	strict bool
	// onList marks a collection that a list item carries too.
	onList bool
	// whole marks a list collection as the whole set.
	whole bool
	// prepare validates the rows and removes repeats.
	prepare func([]json.RawMessage) ([]json.RawMessage, error)
	// write replaces the positional writer of the child.
	write childLinkWriter
	// keyed stores records with an Olist identity instead of positional rows.
	keyed *childCollection
}

// ObservationColumn names one bookkeeping column of the collection.
func (c Collection) ObservationColumn(suffix string) string { return c.Column + "_" + suffix }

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
	Store                       BodyStore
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

var errChildEntry = telemetry.NewCause("invalid child collection entry")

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

// referenceDetail is the detail stage of a reference resource.
func referenceDetail(operation string) DetailPolicy {
	return DetailPolicy{Operation: operation, PendingPredicate: detailPending, MissingFields: ",detail_loaded=false"}
}

var (
	registry []*Table
	byName   map[string]*Table
)

func init() {
	// The order is the order of the dashboard and of the operation lookup.
	registry = slices.Concat(
		[]*Table{orderTable(), receivableTable(), contactTable(), productTable(), payableTable(), orderItemTable(), sellerTable(), depositTable()},
		invoiceTables(), accountTables(), cashTables(), serviceOrderTables(), quoteTables(), purchaseOrderTables(), lookupTables(),
		catalogueTables(), contactChildTables(), receiptTables(), crmTables(), shipmentTables(), productChildTables(), stockTables(),
		priceListTables(), pickingTables(),
	)
	registry = append(registry, markerTables(registry)...)
	registry = append(registry, integratedPaymentTables()...)
	byName = make(map[string]*Table, len(registry))
	for _, t := range registry {
		byName[t.Name] = t
		t.complete()
	}
}

// complete derives the stores that the declarations of a table imply.
func (t *Table) complete() {
	t.statements = new(sync.Map)
	t.Singleton = t.Key == KeySingleton
	if t.Key == KeyPosition {
		t.rows |= positional
	}
	if t.ListOperation != "" {
		t.listReferencePaths = make(map[string]string)
		for _, r := range t.Relations {
			if r.list != "" && !r.unlisted && !strings.Contains(r.list, ",") {
				t.listReferencePaths[r.Column] = r.list
			}
		}
	}
	if t.doc != nil {
		t.doc.t = t
		if t.DecodePage == nil {
			t.DecodePage = pageDecoder(t.doc.identify)
		}
		t.StorePage, t.Detail.Store = t.doc.storeList, t.doc.storeDetail
		return
	}
	if t.identify == nil {
		t.identify = referenceListID
	}
	if t.ListOperation == "" || t.StoreParentPage != nil {
		return
	}
	if t.DecodePage == nil {
		t.DecodePage = t.decodeSweep
	}
	if t.StorePage == nil {
		t.StorePage = t.storePrimary
	}
	if t.AlternateListOperation != "" {
		t.StoreAlternatePage = t.storeAlternate
	}
	if t.Reference && t.Detail.PendingPredicate != "" && t.Detail.Store == nil {
		t.Detail.Store = t.StoreReferenceDetail
	}
}

// Registry returns a copy of every table descriptor.
func Registry() []ResourceSpec {
	specs := make([]ResourceSpec, len(registry))
	for i, t := range registry {
		specs[i] = *t
		specs[i].Relations = slices.Clone(t.Relations)
	}
	return specs
}

// ResourceByName looks up a resource by its persistent identifier.
func ResourceByName(name string) (ResourceSpec, bool) {
	t, ok := byName[name]
	if !ok {
		return ResourceSpec{}, false
	}
	spec := *t
	spec.Relations = slices.Clone(t.Relations)
	return spec, true
}

// table returns the registered descriptor of a resource, or an empty one.
func (r Resource) table() *Table {
	if t, ok := byName[r.Name]; ok {
		return t
	}
	return &Table{}
}

// ClearCollectionsSQL returns the assignments that end the observation of every
// owned collection of a row that a sweep tombstones. missed_scans is the value
// before the update, so a row that this sweep does not tombstone keeps its
// observation (D0079).
func (t Table) ClearCollectionsSQL() string { return t.clearCollectionsSQL("missed_scans>=1") }

func (t Table) clearCollectionsSQL(condition string) string {
	var assignments string
	for _, collection := range t.Collections {
		if collection.Column == "" {
			continue
		}
		for _, suffix := range []string{"checked_at", "revision"} {
			column := collection.ObservationColumn(suffix)
			assignments += "," + column + "=CASE WHEN " + condition + " THEN NULL ELSE " + column + " END"
		}
	}
	return assignments
}

// Collection returns the declared owned collection that holds the rows of a child.
func (t Table) Collection(child Resource) (Collection, bool) {
	for _, collection := range t.Collections {
		if collection.Child == child {
			return collection, true
		}
	}
	return Collection{}, false
}

// ParentColumn returns the column that names the parent of a child resource.
func (t Table) ParentColumn() (string, bool) {
	for _, relation := range t.Relations {
		if t.Parent.Name != "" && relation.Target == t.Parent {
			return relation.Column, true
		}
	}
	return "", false
}

// TableName returns the unqualified English SQL table name.
func (r Resource) TableName() string { return r.Name }
