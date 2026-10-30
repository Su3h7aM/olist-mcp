package mcpserver

import (
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/su3h7am/olist-mcp/internal/replicasync"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Public resource names follow Olist endpoint paths.
const (
	ResourceProdutos = "produtos"
	ResourceContatos = "contatos"
	ResourcePedidos  = "pedidos"
)

// DetailResources is derived from the sync specifications and shared with the gateway.
var DetailResources = func() map[string]replicasync.Endpoint {
	routes := make(map[string]replicasync.Endpoint)
	for _, endpoint := range replicasync.AllEndpoints() {
		if endpoint.Detail == nil {
			continue
		}
		name := strings.TrimPrefix(endpoint.Path, "/")
		if _, exists := routes[name]; exists {
			panic("duplicate detail resource: " + name)
		}
		routes[name] = endpoint
	}
	return routes
}()

func DetailResourceNames() []string {
	names := make([]string, 0, len(DetailResources))
	for name := range DetailResources {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func DetailResource(resource string) (string, replicasync.Endpoint, bool) {
	if endpoint, ok := DetailResources[resource]; ok {
		return resource, endpoint, true
	}
	return "", replicasync.Endpoint{}, false
}

var publicResources = []string{ResourceProdutos, ResourceContatos, ResourcePedidos}

// resourceError reports an unsupported public resource name without leaking
// anything but the name itself.
func resourceError(public string) error {
	return errors.New("unsupported resource " + strconv.Quote(public) + ": no detail endpoint available; use one of " + strings.Join(DetailResourceNames(), ", "))
}

func parseResource(public string) (string, error) {
	if slices.Contains(publicResources, public) {
		return public, nil
	}
	return "", resourceError(public)
}

// grantAccounts returns the account IDs the verified token grants.
func grantAccounts(req *mcp.CallToolRequest) ([]string, bool) {
	if req == nil || req.Extra == nil || req.Extra.TokenInfo == nil {
		return nil, false
	}
	accounts, ok := req.Extra.TokenInfo.Extra["accounts"].([]string)
	if !ok || len(accounts) == 0 {
		return nil, false
	}
	return accounts, true
}

// resolveAccount intersects the account argument with the token grant. An
// explicit account must be granted; an omitted one defaults to the single
// granted account, and is an error when the grant holds more than one.
func resolveAccount(req *mcp.CallToolRequest, account string) (string, error) {
	grant, ok := grantAccounts(req)
	if !ok {
		return "", errors.New("account access denied")
	}
	if account != "" {
		if !slices.Contains(grant, account) {
			return "", errors.New("account access denied")
		}
		return account, nil
	}
	if len(grant) == 1 {
		return grant[0], nil
	}
	return "", errors.New("account is required when the token grants more than one account; call list_accounts to choose one")
}

// inputSchema builds the tool's input schema from its typed input and lets
// the caller pin down what the jsonschema struct tag cannot express: enums,
// minimum and maximum. The tag stays description-only in this SDK.
func inputSchema[T any](set func(*jsonschema.Schema)) (*jsonschema.Schema, error) {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		return nil, err
	}
	if set != nil {
		set(s)
	}
	return s, nil
}

func setEnum(s *jsonschema.Schema, prop string, values ...string) {
	p, ok := s.Properties[prop]
	if !ok || p == nil {
		return
	}
	enum := make([]any, 0, len(values))
	for _, v := range values {
		enum = append(enum, v)
	}
	p.Enum = enum
}

func floatPtr(f float64) *float64 { return &f }

func setBounds(s *jsonschema.Schema, prop string, min, max *float64) {
	p, ok := s.Properties[prop]
	if !ok || p == nil {
		return
	}
	p.Minimum = min
	p.Maximum = max
}

// toolAnnotations marks every tool read-only and idempotent; openWorld is
// true only for tools that read live from Olist.
func toolAnnotations(openWorld bool) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &openWorld}
}
