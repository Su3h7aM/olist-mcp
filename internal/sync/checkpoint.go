package sync

import (
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// The stages of a cycle that a checkpoint records. Between two cycles the stage
// is empty.
const (
	StageList   = "list"
	StageDetail = "detail"
)

// Checkpoint is what a sync job saves after each step. The sync status reads it
// to tell how far a load is.
type Checkpoint struct {
	Stage string
	// Offset is the number of records that the list stage read, of Total, the
	// number that Olist reports for the list.
	Offset, Total int64
	// Sweep is the revision of a full list; zero for a list of changes only.
	Sweep                        int64
	Started, Watermark, LastFull time.Time
	RefreshBefore, LastRefresh   time.Time
	Refreshed                    int
}

// ReportedTotal is the number of records that Olist reported for the last full
// list. It is unknown after a list of changes only, and before the first page
// of a list.
func (c Checkpoint) ReportedTotal() (int64, bool) {
	read := c.Offset > 0 || c.Stage == StageDetail || c.Stage == "" && !c.LastFull.IsZero()
	return c.Total, c.Sweep != 0 && read
}

var jobKinds = map[replica.Resource]string{
	replica.Orders:      OrdersJob,
	replica.Receivables: ReceivablesJob,
	replica.Payables:    PayablesJob,
	replica.Contacts:    ContactsJob,
	replica.Products:    ProductsJob,
}

// JobKind is the kind of the job that syncs a resource. The scheduler also uses
// it as the idempotency key, so each account has one such job.
func JobKind(resource replica.Resource) string { return jobKinds[resource] }
