package admin

import (
	"cmp"
	"maps"
	"slices"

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

// Included returns the capabilities that the grants of one account give, as
// scope IDs.
func Included(grants []storage.ModuleGrant) map[string]bool {
	set := make(map[string]bool)
	for _, grant := range grants {
		for _, id := range capabilities(grant.Module, grant.Level, "") {
			set[id] = true
		}
	}
	return set
}

// capabilities returns the scope IDs of the offered capabilities of a module
// that the level has includes and the level lacks does not.
func capabilities(module string, has, lacks catalog.Capability) []string {
	var ids []string
	for _, capability := range catalog.OfferedLevels(module) {
		if has.Includes(capability) && !lacks.Includes(capability) {
			ids = append(ids, catalog.Scope{Module: module, Capability: capability}.String())
		}
	}
	return ids
}

// EveryModule returns the levels that give every module the level, or the
// highest level below it that the module offers. An empty level gives none.
func EveryModule(level Level) []string {
	var levels []string
	for _, module := range catalog.Modules() {
		if capped := catalog.CapLevel(module, level); capped != "" {
			levels = append(levels, catalog.Scope{Module: module, Capability: capped}.String())
		}
	}
	return levels
}

// SameAccess reports whether two accounts grant the same module levels with the
// same fixed filters.
func SameAccess(a, b []storage.ModuleGrant) bool {
	return maps.EqualFunc(byModule(a), byModule(b), func(x, y storage.ModuleGrant) bool {
		return x.Level == y.Level && maps.EqualFunc(x.FixedFilters, y.FixedFilters, func(left, right map[string][]string) bool {
			return maps.EqualFunc(left, right, slices.Equal)
		})
	})
}

// byModule indexes the grants of one account.
func byModule(grants []storage.ModuleGrant) map[string]storage.ModuleGrant {
	index := make(map[string]storage.ModuleGrant, len(grants))
	for _, grant := range grants {
		index[grant.Module] = grant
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
