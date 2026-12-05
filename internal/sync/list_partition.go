package sync

import (
	"net/url"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	listDriftOverlap = 2
	maxListPages     = 10_000
)

type listPartition struct {
	// Active distinguishes the first partition from pre-partition checkpoints.
	Active      bool
	Index       int
	Base, Total int64
}

func (s *cycle) listParameters(state Checkpoint, params url.Values) (int64, int, error) {
	if s.spec.PartitionFilter == "" {
		return state.Offset, 0, nil
	}
	op, _ := catalog.ByID(s.spec.ListOperation)
	param, _ := op.QueryParameter(s.spec.PartitionFilter)
	if !state.Partition.Active || state.Partition.Index < 0 || state.Partition.Index >= len(param.Enum) ||
		state.Partition.Base < 0 || state.Partition.Base > state.Offset || s.spec.Unpaginated || s.spec.UpdateFilter != "" || state.Sweep == 0 {
		return 0, 0, telemetry.NewCause("invalid partitioned list checkpoint or configuration")
	}
	params.Set(param.Name, param.Enum[state.Partition.Index])
	return state.Offset - state.Partition.Base, len(param.Enum), nil
}

func (c *Checkpoint) advanceList(page *replica.ListPage, offset int64, partitions int, unpaginated bool) bool {
	total := &c.Total
	if partitions != 0 {
		total = &c.Partition.Total
		c.Total = -1
	}
	pageTotal := page.Page.Total
	if page.TotalUnknown {
		pageTotal = -1
	}
	priorTotal := *total
	*total = pageTotal
	rows := int64(len(page.Items))
	end := unpaginated || rows < page.Page.Limit || pageTotal >= 0 && offset+rows >= pageTotal
	c.ListPages++
	page.Page.Offset = c.Offset
	if !end && offset > 0 && pageTotal != priorTotal {
		rows = max(1, rows-listDriftOverlap)
	}
	c.Offset += rows
	if partitions == 0 || !end {
		return end
	}
	if c.Partition.Index == partitions-1 {
		return true
	}
	c.ListPages = 0
	c.Partition = listPartition{Active: true, Index: c.Partition.Index + 1, Base: c.Offset}
	return false
}
