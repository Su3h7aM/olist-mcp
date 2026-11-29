package admin

import (
	"maps"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Fields of the permission form. FilterField names the field of one filter.
const (
	FieldAccounts = "accounts"
	FieldScopes   = "scopes"
)

// maxFilterLength is the longest fixed filter value, in characters.
const maxFilterLength = 256

// FilterField names the form field of the fixed filter on one parameter of an
// operation.
func FilterField(operationID, parameter string) string {
	return "f." + operationID + "." + parameter
}

// ParseFilterField returns the operation and parameter that a FilterField
// name holds.
func ParseFilterField(field string) (operationID, parameter string, ok bool) {
	rest, ok := strings.CutPrefix(field, "f.")
	if !ok {
		return "", "", false
	}
	operationID, parameter, ok = strings.Cut(rest, ".")
	return operationID, parameter, ok && operationID != "" && parameter != ""
}

// Ungrantable reports why the Gateway cannot serve a catalog route.
func Ungrantable(op catalog.Operation) string {
	if op.Scope().Supported() && (op.MirrorRead() || op.MirrorWrite()) {
		return ""
	}
	return "This route is not available"
}

func canGrant(scope catalog.Scope) bool {
	for _, op := range catalog.ScopeOperations(scope) {
		if Ungrantable(op) == "" {
			return true
		}
	}
	return false
}

// PermissionDraft holds selected module capabilities and route filters.
type PermissionDraft struct {
	Accounts        []string
	Scopes          []string
	Filters         map[string]map[string][]string
	Loaded          []string
	ReviewedFilters []string
	Confirmed       string
}

// Selected previews the module grants, with the filters of their routes.
func (d PermissionDraft) Selected() []storage.ModuleGrant {
	grants := make([]storage.ModuleGrant, 0, len(d.Scopes))
	for _, value := range slices.Compact(slices.Sorted(slices.Values(d.Scopes))) {
		grants = append(grants, storage.ModuleGrant{Scope: catalog.ParseScope(value)})
	}
	for operation, values := range d.Filters {
		op, _ := catalog.ByID(operation)
		if i := slices.IndexFunc(grants, func(grant storage.ModuleGrant) bool { return grant.Scope == op.Scope() }); i >= 0 {
			if filters := enteredFilters(values); len(filters) > 0 {
				if grants[i].FixedFilters == nil {
					grants[i].FixedFilters = map[string]map[string][]string{}
				}
				grants[i].FixedFilters[operation] = filters
			}
		}
	}
	return grants
}

func (d PermissionDraft) Grants() ([]storage.ModuleGrant, error) {
	for _, id := range slices.Sorted(maps.Keys(d.Filters)) {
		op, ok := catalog.ByID(id)
		for _, name := range slices.Sorted(maps.Keys(enteredFilters(d.Filters[id]))) {
			if !ok || !slices.Contains(d.Scopes, op.Scope().String()) {
				return nil, FormError{FilterField(id, name), "Select the module capability or clear this filter."}
			}
		}
	}
	grants := d.Selected()
	for _, grant := range grants {
		if err := validateGrant(grant); err != nil {
			return nil, err
		}
	}
	return grants, nil
}

func validateGrant(grant storage.ModuleGrant) error {
	if policy.ValidateScope(grant.Scope) != nil || !canGrant(grant.Scope) {
		return FormError{FieldScopes, "A module capability is unavailable. Reload the page."}
	}
	for _, id := range slices.Sorted(maps.Keys(grant.FixedFilters)) {
		op, ok := catalog.ByID(id)
		if !ok || op.Scope() != grant.Scope {
			return FormError{FieldScopes, "A filter belongs to a route outside the selected module capability."}
		}
		filters := grant.FixedFilters[id]
		for _, name := range slices.Sorted(maps.Keys(filters)) {
			field := FilterField(id, name)
			for _, value := range filters[name] {
				if _, err := formText(field, value, maxFilterLength, ""); err != nil {
					return err
				}
			}
			if err := policy.ValidateParameters(op, map[string][]string{name: filters[name]}); err != nil {
				return FormError{field, filterRule(op, name)}
			}
		}
	}
	return nil
}

// enteredFilters trims the values and drops the empty ones. It returns nil
// when no filter remains.
func enteredFilters(entered map[string][]string) map[string][]string {
	var filters map[string][]string
	for name, values := range entered {
		var kept []string
		for _, value := range values {
			if value = strings.TrimSpace(value); value != "" {
				kept = append(kept, value)
			}
		}
		if len(kept) == 0 {
			continue
		}
		if filters == nil {
			filters = make(map[string][]string)
		}
		filters[name] = kept
	}
	return filters
}

// UnknownFilter refuses a filter on a parameter that the catalog does not
// list, for example after a new Olist contract. Saving without it would widen
// the access without a word.
const UnknownFilter = "Olist no longer lists this parameter. Clear the field to save."

func filterRule(op catalog.Operation, name string) string {
	parameter, known := op.QueryParameter(name)
	switch {
	case !known:
		return UnknownFilter
	case len(parameter.Enum) > 0:
		return "Choose one of the listed values."
	case parameter.Type == "integer":
		return "Enter a whole number."
	case parameter.Type == "number":
		return "Enter a number."
	case parameter.Type == "boolean":
		return "Choose true or false."
	}
	return "This value is not valid."
}

// Exposure is a granted route that reads by ID below a granted list with a
// fixed filter. The filter does not limit what the route returns (D0041).
type Exposure struct {
	List, Route catalog.Operation
}

// UnfilteredRoutes returns the exposures of the grants of one account.
func UnfilteredRoutes(grants []storage.ModuleGrant) []Exposure {
	var lists, routes []catalog.Operation
	for _, grant := range grants {
		if grant.Capability != catalog.Read {
			continue
		}
		for _, op := range catalog.ScopeOperations(grant.Scope) {
			if !op.MirrorRead() {
				continue
			}
			if op.List && len(grant.FixedFilters[op.ID]) > 0 {
				lists = append(lists, op)
			}
			if len(op.PathParams) > 0 {
				routes = append(routes, op)
			}
		}
	}
	var found []Exposure
	for _, list := range lists {
		for _, route := range routes {
			if len(route.PathParams) > len(list.PathParams) && strings.HasPrefix(route.Path, list.Path+"/") {
				found = append(found, Exposure{List: list, Route: route})
			}
		}
	}
	return found
}
