package catalog

import (
	_ "embed"
	"encoding/json"
	"strings"
)

type Capability string

const (
	Read       Capability = "read"
	InsertEdit Capability = "insert_edit"
	Delete     Capability = "delete"
)

// Scope is one application module capability.
type Scope struct {
	Module     string
	Capability Capability
}

func (s Scope) String() string { return s.Module + ":" + string(s.Capability) }

func ParseScope(value string) Scope {
	module, capability, _ := strings.Cut(value, ":")
	return Scope{Module: module, Capability: Capability(capability)}
}

//go:embed modules.json
var moduleData []byte

var scopesByOperation, moduleLabels, supportedScopes = loadModules(moduleData)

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

func knownCapability(capability Capability) bool {
	return capability == Read || capability == InsertEdit || capability == Delete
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
