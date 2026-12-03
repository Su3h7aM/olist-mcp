package policy

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

type Credential struct {
	ID, Name, TokenPrefix string
	RatePerMinute         int
	// Accounts holds the grants of each account, by account slug and module ID.
	Accounts map[string]map[string]ModuleGrant
}

// ModuleGrant is the level of a credential on a module of one account and the
// fixed filters of the module's routes, keyed by operation ID.
type ModuleGrant struct {
	Level   catalog.Capability
	Filters map[string]map[string][]string
}

// Granted reports whether the grants of one account give a capability on a
// module. This is the only rule that turns a level into access.
func Granted(grants map[string]ModuleGrant, scope catalog.Scope) bool {
	return grants[scope.Module].Level.Includes(scope.Capability)
}

type Request struct {
	OperationID         string
	Accounts            []string
	Parameters          map[string][]string
	MalformedParameters bool
}

type Selection struct {
	Account      string
	Parameters   map[string][]string
	FixedFilters map[string][]string
}

type Refusal string

const (
	Unauthenticated Refusal = "credential required"
	UnknownAccount  Refusal = "account not found"
	AccountCount    Refusal = "exactly one account is required"
	DeniedOperation Refusal = "operation not granted"
	InvalidParams   Refusal = "invalid parameters"
	FixedOverride   Refusal = "fixed parameter supplied by caller"
	InvalidGrant    Refusal = "invalid module grant"
)

func (r Refusal) Error() string { return string(r) }

func Authorize(credential *Credential, request Request) ([]Selection, error) {
	if credential == nil || credential.ID == "" {
		return nil, Unauthenticated
	}
	op, ok := catalog.ByID(request.OperationID)
	scope := op.Scope()
	if !ok || scope == (catalog.Scope{}) {
		return nil, DeniedOperation
	}

	slugs := request.Accounts
	if slugs == nil {
		// Without contas the request covers every account where this
		// operation is granted, not every account of the credential.
		for slug, grants := range credential.Accounts {
			if Granted(grants, scope) {
				slugs = append(slugs, slug)
			}
		}
		if len(slugs) == 0 {
			return nil, DeniedOperation
		}
	}
	selected := make([]Selection, 0, len(slugs))
	seen := make(map[string]struct{}, len(slugs))
	for _, slug := range slugs {
		if _, ok := credential.Accounts[slug]; !ok || accounts.ValidateSlug(slug) != nil {
			return nil, UnknownAccount
		}
		if _, duplicate := seen[slug]; !duplicate {
			selected = append(selected, Selection{Account: slug})
			seen[slug] = struct{}{}
		}
	}
	if len(selected) == 0 {
		return nil, UnknownAccount
	}
	for index := range selected {
		selection := &selected[index]
		grants := credential.Accounts[selection.Account]
		if !Granted(grants, scope) {
			return nil, DeniedOperation
		}
		selection.FixedFilters = grants[scope.Module].Filters[op.ID]
	}
	if (op.Method != "GET" || !op.List || len(op.PathParams) != 0) && len(selected) != 1 {
		return nil, AccountCount
	}
	if request.MalformedParameters || ValidateParameters(op, request.Parameters) != nil {
		return nil, InvalidParams
	}
	slices.SortFunc(selected, func(left, right Selection) int { return strings.Compare(left.Account, right.Account) })
	for index := range selected {
		selection := &selected[index]
		fixed := selection.FixedFilters
		if ValidateParameters(op, fixed) != nil {
			return nil, InvalidGrant
		}
		selection.Parameters = make(map[string][]string, len(request.Parameters)+len(fixed))
		for name, values := range request.Parameters {
			selection.Parameters[name] = slices.Clone(values)
		}
		selection.FixedFilters = make(map[string][]string, len(fixed))
		for name, values := range fixed {
			if _, exists := request.Parameters[name]; exists {
				return nil, FixedOverride
			}
			selection.Parameters[name] = slices.Clone(values)
			selection.FixedFilters[name] = slices.Clone(values)
		}
	}
	return selected, nil
}

// reserved parameters belong to the Gateway: a caller never sends them to
// Olist and a grant never fixes them.
var reserved = []string{"contas", "access_token"}

// Filterable returns the query parameters of op that a grant can fix.
func Filterable(op catalog.Operation) []catalog.Parameter {
	return slices.DeleteFunc(slices.Clone(op.Query), func(parameter catalog.Parameter) bool {
		return slices.Contains(reserved, parameter.Name)
	})
}

// ValidateParameters checks query parameters against the catalog operation:
// known and not reserved names, value counts, types and enums.
func ValidateParameters(op catalog.Operation, parameters map[string][]string) error {
	for name, values := range parameters {
		parameter, ok := op.QueryParameter(name)
		if !ok || slices.Contains(reserved, name) {
			return fmt.Errorf("operation %q has no query parameter %q", op.ID, name)
		}
		if len(values) == 0 || !parameter.Array && len(values) != 1 {
			return fmt.Errorf("operation %q has invalid value count for %q", op.ID, name)
		}
		for _, value := range values {
			if !parameter.Valid(value) {
				return fmt.Errorf("operation %q has invalid value for %q", op.ID, name)
			}
		}
	}
	return nil
}
