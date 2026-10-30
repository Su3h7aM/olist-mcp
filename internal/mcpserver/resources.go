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

// Public resource names and the single mapping to Olist's stored names.
// Agents only ever see the English names; every backend call uses the mapped
// stored name. Reject anything else through the schema enum and parseResource.
const (
	ResourceProducts  = "products"
	ResourceCustomers = "customers"
	ResourceOrders    = "orders"
)

// DetailResources is derived from the sync specifications and shared with the gateway.
var DetailResources = func() map[string]replicasync.Endpoint {
	routes := make(map[string]replicasync.Endpoint)
	stages := [][]replicasync.Endpoint{replicasync.Stage0Endpoints(), replicasync.Stage1Endpoints(), replicasync.Stage2Endpoints(), replicasync.ChildrenEndpoints()}
	for _, stage := range stages {
		for _, endpoint := range stage {
			if endpoint.Detail == nil {
				continue
			}
			name := endpoint.Name
			if name == "contacts" {
				name = ResourceCustomers
			}
			routes[name] = endpoint
		}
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
	for name, endpoint := range DetailResources {
		if resource == strings.TrimPrefix(endpoint.Path, "/") {
			return name, endpoint, true
		}
	}
	return "", replicasync.Endpoint{}, false
}

// ViewSummary returns the small per-resource field set; ViewFull returns the
// whole stored payload.
const (
	ViewSummary = "summary"
	ViewFull    = "full"
)

var publicResources = []string{ResourceProducts, ResourceCustomers, ResourceOrders}

// storedResource maps one public resource name to the name Olist and the
// replica store use: products to "produtos", customers to "contatos" and
// orders to "pedidos".
func storedResource(public string) (string, error) {
	switch public {
	case ResourceProducts:
		return "produtos", nil
	case ResourceCustomers:
		return "contatos", nil
	case ResourceOrders:
		return "pedidos", nil
	default:
		return "", resourceError(public)
	}
}

// resourceError reports an unsupported public resource name without leaking
// anything but the name itself.
func resourceError(public string) error {
	return errors.New("unsupported resource " + strconv.Quote(public) + ": no detail endpoint available; use one of " + strings.Join(DetailResourceNames(), ", "))
}

func parseResource(public string) (string, error) {
	stored, err := storedResource(public)
	if err != nil {
		return "", resourceError(public)
	}
	return stored, nil
}

// parseView resolves the view parameter, defaulting an omission to summary.
func parseView(view string) (string, error) {
	if view == "" {
		return ViewSummary, nil
	}
	if view != ViewSummary && view != ViewFull {
		return "", errors.New("unsupported view " + strconv.Quote(view) + ": use summary or full")
	}
	return view, nil
}

// Status domains from the Olist API schema (/tmp/swagger.json). Products use
// situacao A/I/E; customers use situacao B/A/I/E or statusCrm L/P/C/I;
// orders use the numeric situation codes 0 to 10.
var (
	productStatuses  = []string{"A", "I", "E"}
	customerStatuses = []string{"A", "B", "C", "E", "I", "L", "P"}
)

// searchStatusValues is the union of every per-resource status domain, so the
// schema enum can reject anything else while the handler refines per resource.
var searchStatusValues = []string{"A", "B", "C", "E", "I", "L", "P", "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}

// validateStatus checks a status filter against the resource's own domain.
func validateStatus(public, status string) error {
	if status == "" {
		return nil
	}
	switch public {
	case ResourceProducts:
		if slices.Contains(productStatuses, status) {
			return nil
		}
		return errors.New("invalid status for products: use one of A (active), I (inactive), E (deleted)")
	case ResourceCustomers:
		if slices.Contains(customerStatuses, status) {
			return nil
		}
		return errors.New("invalid status for customers: use situacao B (active), A (active with system access), I (inactive), E (deleted) or statusCrm L (lead), P (prospect), C (client), I (inactive)")
	case ResourceOrders:
		if n, err := strconv.Atoi(status); err == nil && n >= 0 && n <= 10 {
			return nil
		}
		return errors.New("invalid status for orders: use a situation code from 0 (Aberta) to 10 (Em Devolucao)")
	default:
		return resourceError(public)
	}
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

// summarizeView projects a decoded stored payload onto the small explicit
// per-resource summary field set. Full payloads pass through untouched.
// Products: id, sku, descricao, gtin, situacao, unidade. Customers: id, nome,
// cpfCnpj, email, telefone, situacao. Orders: id, numeroPedido, data (detail
// field data, else list field dataCriacao), situacao, cliente (id and nome),
// valorTotalPedido (detail field valorTotalPedido, else list field valor).
// A key is present only when its value is.
func summarizeView(stored string, payload any) any {
	m, ok := payload.(map[string]any)
	if !ok {
		return payload
	}
	switch stored {
	case "produtos":
		return pickKeys(m, "id", "sku", "descricao", "gtin", "situacao", "unidade")
	case "contatos":
		return pickKeys(m, "id", "nome", "cpfCnpj", "email", "telefone", "situacao")
	case "pedidos":
		out := pickKeys(m, "id", "numeroPedido", "situacao")
		if v, ok := m["data"]; ok && v != nil {
			out["data"] = v
		} else if v, ok := m["dataCriacao"]; ok && v != nil {
			out["data"] = v
		}
		if cliente, ok := m["cliente"].(map[string]any); ok && cliente != nil {
			out["cliente"] = pickKeys(cliente, "id", "nome")
		}
		if v, ok := m["valorTotalPedido"]; ok && v != nil {
			out["valorTotalPedido"] = v
		} else if v, ok := m["valor"]; ok && v != nil {
			out["valorTotalPedido"] = v
		}
		return out
	default:
		return payload
	}
}

func pickKeys(m map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			out[k] = v
		}
	}
	return out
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
