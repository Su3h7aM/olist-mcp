package sync

import (
	"net/url"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// listPartition tracks progress inside one filter value. The main offset counts
// rows across all values, so a sweep assigns one position to each observed row.
type listPartition struct {
	// Active distinguishes a partitioned sweep from old checkpoints.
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

func (c *Checkpoint) advanceList(page *replica.ListPage, offset int64, partitions int, unpaginated bool) (bool, error) {
	previousTotal := c.Total
	if partitions != 0 {
		previousTotal = c.Partition.Total
	}
	if offset != 0 && previousTotal >= 0 && (page.TotalUnknown || page.Page.Total != previousTotal) {
		return false, replica.ErrSweepChanged
	}
	localTotal := page.Page.Total
	if page.TotalUnknown {
		localTotal = -1
	}
	end := localTotal >= 0 && (unpaginated || offset+int64(len(page.Items)) >= localTotal)
	page.Page.Offset = c.Offset
	c.Offset += int64(len(page.Items))
	c.Total = localTotal
	if partitions == 0 {
		return end, nil
	}
	c.Partition.Total = localTotal
	c.Total = -1
	if end {
		if c.Partition.Index == partitions-1 {
			c.Total = c.Offset
			return true, nil
		}
		c.Partition = listPartition{Active: true, Index: c.Partition.Index + 1, Base: c.Offset}
	}
	return false, nil
}
