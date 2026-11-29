package admin

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Level is what an operation lets a client do. A bulk choice and a summary of
// access never mix levels, so a read never brings a write or a delete.
type Level string

const (
	LevelRead   Level = "read"
	LevelWrite  Level = "write"
	LevelDelete Level = "delete"
)

// LevelOf returns the level of an operation, by its method.
func LevelOf(op catalog.Operation) Level {
	switch op.Method {
	case http.MethodGet:
		return LevelRead
	case http.MethodDelete:
		return LevelDelete
	}
	return LevelWrite
}

// Resource is the operations of one catalog tag.
type Resource struct {
	Name       string
	Operations []catalog.Operation
}

// Resources groups the catalog by tag, in the order of the names, with the
// operations that can be granted first in each resource.
func Resources() []Resource {
	rank := func(op catalog.Operation) int {
		if Ungrantable(op) == "" {
			return 0
		}
		return 1
	}
	operations := catalog.Operations()
	slices.SortStableFunc(operations, func(a, b catalog.Operation) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Tag), strings.ToLower(b.Tag)),
			cmp.Compare(rank(a), rank(b)),
		)
	})
	var resources []Resource
	for _, op := range operations {
		if len(resources) == 0 || resources[len(resources)-1].Name != op.Tag {
			resources = append(resources, Resource{Name: op.Tag})
		}
		last := &resources[len(resources)-1]
		last.Operations = append(last.Operations, op)
	}
	return resources
}

// Grantable returns the operations of the resource that can be granted at one
// of the levels.
func (r Resource) Grantable(levels ...Level) []catalog.Operation {
	var found []catalog.Operation
	for _, op := range r.Operations {
		if Ungrantable(op) == "" && slices.Contains(levels, LevelOf(op)) {
			found = append(found, op)
		}
	}
	return found
}

// ResourceAccess is the part of one resource that a set of operations covers at
// one level.
type ResourceAccess struct {
	Resource string
	Granted  []catalog.Operation
	// Total counts the operations of the resource that can be granted at the
	// level.
	Total int
}

// Access summarizes the chosen operations of one level by resource. Resources
// without a chosen operation are left out. IDs that cannot be granted do not
// count.
func Access(resources []Resource, chosen map[string]bool, level Level) []ResourceAccess {
	var summary []ResourceAccess
	for _, resource := range resources {
		grantable := resource.Grantable(level)
		access := ResourceAccess{Resource: resource.Name, Total: len(grantable)}
		for _, op := range grantable {
			if chosen[op.ID] {
				access.Granted = append(access.Granted, op)
			}
		}
		if len(access.Granted) > 0 {
			summary = append(summary, access)
		}
	}
	return summary
}

// BulkMode says what a bulk choice does with its operations.
type BulkMode string

const (
	BulkSelect BulkMode = "select"
	BulkClear  BulkMode = "clear"
	// BulkToggle clears the operations when all of them are chosen, and
	// selects them otherwise.
	BulkToggle BulkMode = "toggle"
)

// BulkChange selects or clears the grantable operations of some levels, in one
// resource or, when Resource is empty, in all of them.
type BulkChange struct {
	Mode     BulkMode
	Levels   []Level
	Resource string
}

// String is the form value of the change; ParseBulkChange reads it.
func (c BulkChange) String() string {
	levels := make([]string, len(c.Levels))
	for i, level := range c.Levels {
		levels[i] = string(level)
	}
	return string(c.Mode) + ":" + strings.Join(levels, "+") + ":" + c.Resource
}

// ParseBulkChange reads a form value that BulkChange.String wrote.
func ParseBulkChange(value string) (BulkChange, bool) {
	parts := strings.SplitN(value, ":", 3)
	if len(parts) != 3 {
		return BulkChange{}, false
	}
	change := BulkChange{Mode: BulkMode(parts[0]), Resource: parts[2]}
	if !slices.Contains([]BulkMode{BulkSelect, BulkClear, BulkToggle}, change.Mode) {
		return BulkChange{}, false
	}
	for _, name := range strings.Split(parts[1], "+") {
		level := Level(name)
		if !slices.Contains([]Level{LevelRead, LevelWrite, LevelDelete}, level) {
			return BulkChange{}, false
		}
		change.Levels = append(change.Levels, level)
	}
	return change, true
}

// Apply returns the chosen operations after the change, sorted, each once.
// Operations outside the change stay as they are.
func (c BulkChange) Apply(resources []Resource, chosen []string) []string {
	set := make(map[string]bool, len(chosen))
	for _, id := range chosen {
		set[id] = true
	}
	var targets []string
	for _, resource := range resources {
		if c.Resource != "" && resource.Name != c.Resource {
			continue
		}
		for _, op := range resource.Grantable(c.Levels...) {
			targets = append(targets, op.ID)
		}
	}
	selected := c.Mode == BulkSelect
	if c.Mode == BulkToggle {
		selected = slices.ContainsFunc(targets, func(id string) bool { return !set[id] })
	}
	for _, id := range targets {
		if selected {
			set[id] = true
		} else {
			delete(set, id)
		}
	}
	return slices.Sorted(maps.Keys(set))
}

// SameAccess reports whether two accounts grant the same operations with the
// same fixed filters.
func SameAccess(a, b []storage.OperationGrant) bool {
	return maps.EqualFunc(filtersByOperation(a), filtersByOperation(b), func(x, y map[string][]string) bool {
		return maps.EqualFunc(x, y, slices.Equal)
	})
}

// filtersByOperation indexes the grants of one account.
func filtersByOperation(grants []storage.OperationGrant) map[string]map[string][]string {
	index := make(map[string]map[string][]string, len(grants))
	for _, grant := range grants {
		index[grant.OperationID] = grant.FixedFilters
	}
	return index
}
