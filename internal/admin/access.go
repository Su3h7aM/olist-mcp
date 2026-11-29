package admin

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type Level = catalog.Capability

const (
	LevelRead   = catalog.Read
	LevelWrite  = catalog.InsertEdit
	LevelDelete = catalog.Delete
)

func LevelOf(op catalog.Operation) Level { return op.Scope().Capability }

// Resource is one Olist module and its catalog operations.
type Resource struct {
	ID, Name   string
	Operations []catalog.Operation
}

func Resources() []Resource {
	modules := make(map[string][]catalog.Operation)
	for _, op := range catalog.Operations() {
		if scope := op.Scope(); scope.Module != "" {
			modules[scope.Module] = append(modules[scope.Module], op)
		}
	}
	resources := make([]Resource, 0, len(modules))
	for id, ops := range modules {
		resources = append(resources, Resource{ID: id, Name: catalog.ModuleLabel(id), Operations: ops})
	}
	slices.SortFunc(resources, func(a, b Resource) int { return cmp.Compare(a.Name, b.Name) })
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

// ResourceAccess lists the served routes of one selected module capability.
type ResourceAccess struct {
	Resource string
	Granted  []catalog.Operation
}

func Access(resources []Resource, chosen map[string]bool, level Level) []ResourceAccess {
	var summary []ResourceAccess
	for _, resource := range resources {
		scope := catalog.Scope{Module: resource.ID, Capability: level}
		if !chosen[scope.String()] {
			continue
		}
		if served := resource.Grantable(level); len(served) > 0 {
			summary = append(summary, ResourceAccess{Resource: resource.Name, Granted: served})
		}
	}
	return summary
}

// BulkMode specifies how a bulk choice changes module capabilities.
type BulkMode string

const (
	BulkSelect BulkMode = "select"
	BulkClear  BulkMode = "clear"
	// BulkToggle clears all selected capabilities or selects all targets.
	BulkToggle BulkMode = "toggle"
)

// BulkChange selects or clears capabilities in one module or all modules.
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

// Apply returns the selected capabilities in sorted order.
func (c BulkChange) Apply(resources []Resource, chosen []string) []string {
	set := make(map[string]bool, len(chosen))
	for _, id := range chosen {
		set[id] = true
	}
	var targets []string
	for _, resource := range resources {
		if c.Resource != "" && resource.ID != c.Resource {
			continue
		}
		for _, level := range c.Levels {
			if len(resource.Grantable(level)) > 0 {
				targets = append(targets, (catalog.Scope{Module: resource.ID, Capability: level}).String())
			}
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

// SameAccess reports whether the accounts grant the same module capabilities
// with the same fixed filters.
func SameAccess(a, b []storage.ModuleGrant) bool {
	return maps.EqualFunc(filtersByScope(a), filtersByScope(b), func(x, y map[string]map[string][]string) bool {
		return maps.EqualFunc(x, y, func(left, right map[string][]string) bool {
			return maps.EqualFunc(left, right, slices.Equal)
		})
	})
}

func filtersByScope(grants []storage.ModuleGrant) map[string]map[string]map[string][]string {
	index := make(map[string]map[string]map[string][]string, len(grants))
	for _, grant := range grants {
		index[grant.Scope.String()] = grant.FixedFilters
	}
	return index
}

func filtersByOperation(grants []storage.ModuleGrant) map[string]map[string][]string {
	index := map[string]map[string][]string{}
	for _, grant := range grants {
		maps.Copy(index, grant.FixedFilters)
	}
	return index
}
