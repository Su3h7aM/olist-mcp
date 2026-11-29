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

var scopes, moduleLabels = loadModules()

func loadModules() (map[string]Scope, map[string]string) {
	var data struct {
		Modules []struct {
			ID, Label string
			Tags      []string
		}
		Capabilities   map[string]Capability
		UnverifiedTags []string `json:"unverified_tags"`
	}
	if err := json.Unmarshal(moduleData, &data); err != nil {
		panic(err)
	}
	labels, tags := map[string]string{}, map[string]string{}
	for _, module := range data.Modules {
		if _, exists := labels[module.ID]; exists || module.ID == "" || module.Label == "" {
			panic("invalid catalog module: " + module.ID)
		}
		labels[module.ID] = module.Label
		for _, tag := range module.Tags {
			if _, exists := tags[tag]; exists {
				panic("duplicate catalog module tag: " + tag)
			}
			tags[tag] = module.ID
		}
	}
	for _, tag := range data.UnverifiedTags {
		if tags[tag] == "" {
			panic("unknown unverified catalog tag: " + tag)
		}
	}
	scopes := make(map[string]Scope, len(operations))
	for _, op := range operations {
		capability := data.Capabilities[op.Method]
		module := tags[op.Tag]
		if module != "" && (capability == Read || capability == InsertEdit || capability == Delete) {
			scopes[op.ID] = Scope{Module: module, Capability: capability}
		}
	}
	return scopes, labels
}

// Scope returns the reviewed permission for the operation. The zero value
// denies access when the contract includes an unmapped operation.
func (o Operation) Scope() Scope { return scopes[o.ID] }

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
