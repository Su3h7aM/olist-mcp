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

// listPartition is the part that a sweep reads: one value of a partition filter,
// or one list route of a resource with two.
type listPartition struct {
	// Active distinguishes the first partition from pre-partition checkpoints.
	Active      bool
	Index       int
	Base, Total int64
	// The list routes that Olist refused in this sweep.
	PrimaryRefused, AlternateRefused bool `json:",omitempty"`
}

// partitioned reports whether a sweep reads the list in more than one part.
func partitioned(spec replica.ResourceSpec) bool {
	return spec.PartitionFilter != "" || spec.AlternateListOperation != ""
}

// listRequest is the next page of a list. offset is relative to its part.
type listRequest struct {
	operation string
	route     replica.ListRoute
	offset    int64
	// parts counts the partitions or routes of the sweep, and is zero for a
	// list that is read as one.
	parts int
}

func (s *cycle) listParameters(state Checkpoint, params url.Values) (listRequest, error) {
	request := listRequest{operation: s.spec.ListOperation, route: replica.PrimaryRoute, offset: state.Offset}
	if !partitioned(s.spec) {
		return request, nil
	}
	invalid := telemetry.NewCause("invalid partitioned list checkpoint or configuration")
	if !state.Partition.Active || state.Partition.Index < 0 || state.Partition.Base < 0 || state.Partition.Base > state.Offset ||
		s.spec.Unpaginated || s.spec.UpdateFilter != "" || state.Sweep == 0 {
		return request, invalid
	}
	request.offset = state.Offset - state.Partition.Base
	if routes := s.spec.ListRoutes(); len(routes) > 1 {
		if s.spec.PartitionFilter != "" || state.Partition.Index >= len(routes) {
			return request, invalid
		}
		request.route, request.parts = routes[state.Partition.Index], len(routes)
		if request.route == replica.AlternateRoute {
			request.operation = s.spec.AlternateListOperation
		}
		return request, nil
	}
	op, _ := catalog.ByID(s.spec.ListOperation)
	param, _ := op.QueryParameter(s.spec.PartitionFilter)
	if state.Partition.Index >= len(param.Enum) {
		return request, invalid
	}
	params.Set(param.Name, param.Enum[state.Partition.Index])
	request.parts = len(param.Enum)
	return request, nil
}

// refusePrimaryRoute moves a sweep of two list routes to the alternate one.
// Olist can grant one of the lists and not the other.
func (c *Checkpoint) refusePrimaryRoute() {
	c.ListPages = 0
	c.Partition = listPartition{Active: true, Index: 1, Base: c.Offset, PrimaryRefused: true}
}

// refusedRoutes returns the list routes that the sweep could not read.
func (p listPartition) refusedRoutes() []replica.ListRoute {
	var refused []replica.ListRoute
	if p.PrimaryRefused {
		refused = append(refused, replica.PrimaryRoute)
	}
	if p.AlternateRefused {
		refused = append(refused, replica.AlternateRoute)
	}
	return refused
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
