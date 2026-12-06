package sync

import (
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// The stages of a cycle that a checkpoint records. Between two cycles the stage
// is empty.
const (
	StageList     = replica.StageList
	StageDetail   = replica.StageDetail
	StageChildren = "children"
)

// Checkpoint is what a sync job saves after each step. The sync status reads it
// to tell how far a load is.
type Checkpoint struct {
	Stage  string
	Calls  callTotals  `json:",omitzero"`
	Outage outageState `json:",omitzero"`
	// Offset counts observations read in the list stage. Total is the list size,
	// or -1 if unknown. For a partitioned list, Total counts distinct records
	// after the list stage completes.
	Offset, Total int64
	Partition     listPartition `json:",omitzero"`
	ListPages     int           `json:",omitzero"`
	// Restarts counts the sweep restarts and parent waits since the last
	// completed list. It sets the retry backoff.
	Restarts int `json:",omitzero"`
	// Sweep is the revision of a full list; zero for a list of changes only.
	Sweep                        int64
	Started, Watermark, LastFull time.Time
	// Parent is the parent whose children the children stage is collecting, and
	// zero between two collections. ParentCursor is the last parent whose
	// collection completed, so a sweep resumes after it. ParentOffset and
	// ParentTotal page the collection, and ParentRevision is the one observation
	// revision that every page of a collection shares.
	Parent, ParentCursor, ParentOffset, ParentTotal, ParentRevision int64
	Related                                                         *relatedCheckpoint `json:",omitempty"`
	// Confirm is the detail check of the second misses after the last page of
	// a full list. It is nil in all other steps.
	Confirm *sweepConfirmation `json:",omitempty"`
}

// sweepRestartDelay counts one more restart and returns its retry delay. The
// delay starts at sweepRetry and doubles up to maxSweepRetry.
func (c *Checkpoint) sweepRestartDelay() time.Duration {
	c.Restarts = min(max(c.Restarts, 0)+1, 5)
	return min(sweepRetry*time.Duration(1<<uint(c.Restarts-1)), maxSweepRetry)
}

type relatedCheckpoint struct {
	ID, Revision int64
	Reads        []replica.RelatedRead
}

// ReportedTotal is the number of records in the last full list. It is unknown after a list of changes only, and before the first page
// of a list.
func (c Checkpoint) ReportedTotal() (int64, bool) {
	read := c.Offset > 0 || c.Stage == StageDetail || c.Stage == "" && !c.LastFull.IsZero()
	return c.Total, c.Sweep != 0 && read && c.Total >= 0
}
