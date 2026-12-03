package catalog

import (
	_ "embed"
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

type Capability string

const (
	Read       Capability = "read"
	InsertEdit Capability = "insert_edit"
	Delete     Capability = "delete"
)

// hierarchy orders the capabilities from lowest to highest. A level includes
// every capability before it (D0086).
var hierarchy = []Capability{Read, InsertEdit, Delete}

func (c Capability) rank() int { return slices.Index(hierarchy, c) + 1 }

// Includes reports whether the level c grants capability: delete includes
// insert_edit and read, and insert_edit includes read. An unknown value grants
// nothing and is never granted.
func (c Capability) Includes(capability Capability) bool {
	return capability.rank() > 0 && c.rank() >= capability.rank()
}

// Scope is one application module capability.
type Scope struct {
	Module     string
	Capability Capability
}

// String writes the scope as "<module>.<capability>"; ParseScope reads it.
func (s Scope) String() string { return s.Module + "." + string(s.Capability) }

func ParseScope(value string) Scope {
	module, capability, _ := strings.Cut(value, ".")
	return Scope{Module: module, Capability: Capability(capability)}
}

// Includes reports whether the level s of a module grants the capability other.
func (s Scope) Includes(other Scope) bool {
	return s.Module == other.Module && s.Capability.Includes(other.Capability)
}

//go:embed modules.json
var moduleData []byte

var scopesByOperation, moduleLabels, supportedScopes = loadModules(moduleData)

var offeredLevels = offered()

func loadModules(raw []byte) (map[string]Scope, map[string]string, map[Scope]struct{}) {
	var data struct {
		Modules []struct {
			ID, Label    string
			Tags         []string
			Capabilities []Capability
		}
		Capabilities       map[string]Capability
		OperationOverrides map[string]Capability `json:"operation_overrides"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		panic(err)
	}
	labels, tags := map[string]string{}, map[string]string{}
	supported := make(map[Scope]struct{})
	for _, module := range data.Modules {
		if _, exists := labels[module.ID]; exists || module.ID == "" || module.Label == "" || len(module.Capabilities) == 0 {
			panic("invalid catalog module: " + module.ID)
		}
		labels[module.ID] = module.Label
		for _, capability := range module.Capabilities {
			if !knownCapability(capability) {
				panic("unknown capability for catalog module: " + module.ID + ": " + string(capability))
			}
			supported[Scope{Module: module.ID, Capability: capability}] = struct{}{}
		}
		for _, tag := range module.Tags {
			if _, exists := tags[tag]; exists {
				panic("duplicate catalog module tag: " + tag)
			}
			tags[tag] = module.ID
		}
	}
	scopes := make(map[string]Scope, len(operations))
	for _, op := range operations {
		capability := data.Capabilities[op.Method]
		module := tags[op.Tag]
		if override, ok := data.OperationOverrides[op.ID]; ok {
			if _, ok := supported[Scope{Module: module, Capability: override}]; !ok {
				panic("invalid capability override for catalog operation: " + op.ID)
			}
			capability = override
			delete(data.OperationOverrides, op.ID)
		}
		scope := Scope{Module: module, Capability: capability}
		if _, ok := supported[scope]; ok {
			scopes[op.ID] = scope
		}
	}
	if len(data.OperationOverrides) != 0 {
		panic("capability override for unknown catalog operation")
	}
	return scopes, labels, supported
}

// Scope returns the reviewed permission for the operation. The zero value
// denies access when the contract includes an unmapped operation.
func (o Operation) Scope() Scope { return scopesByOperation[o.ID] }

// Supported reports whether Olist offers this capability for the module.
func (s Scope) Supported() bool {
	_, ok := supportedScopes[s]
	return ok
}

func knownCapability(capability Capability) bool { return capability.rank() > 0 }

// offered keeps the levels of each module that Olist offers and that cover at
// least one operation the Gateway serves. Every read root and document is
// served by a read operation, so a module with one offers read.
func offered() map[string][]Capability {
	covered := make(map[Scope]bool)
	for _, op := range operations {
		if op.Served() {
			covered[scopesByOperation[op.ID]] = true
		}
	}
	result := make(map[string][]Capability, len(moduleLabels))
	for module := range moduleLabels {
		result[module] = nil
		for _, level := range hierarchy {
			scope := Scope{Module: module, Capability: level}
			if scope.Supported() && covered[scope] {
				result[module] = append(result[module], level)
			}
		}
	}
	return result
}

// Modules returns the IDs of the application modules, sorted.
func Modules() []string { return slices.Sorted(maps.Keys(moduleLabels)) }

// OfferedLevels returns the levels that a credential can hold on module, from
// lowest to highest. It is empty for an unknown module and for one without
// operations. The dashboard, the permission validation and the grant cutover
// all use it.
func OfferedLevels(module string) []Capability { return slices.Clone(offeredLevels[module]) }

// Offered reports whether a credential can hold the level of the scope.
func (s Scope) Offered() bool { return slices.Contains(offeredLevels[s.Module], s.Capability) }

// CapLevel returns the highest level of module that level includes, or "" when
// the module offers none of them.
func CapLevel(module string, level Capability) Capability {
	for _, candidate := range slices.Backward(offeredLevels[module]) {
		if level.Includes(candidate) {
			return candidate
		}
	}
	return ""
}

func ModuleLabel(module string) string { return moduleLabels[module] }

// ScopeOperations returns the catalog operations covered by scope.
func ScopeOperations(scope Scope) []Operation {
	var result []Operation
	for _, op := range operations {
		if op.Scope() == scope && scope != (Scope{}) {
			result = append(result, clone(op))
		}
	}
	return result
}
