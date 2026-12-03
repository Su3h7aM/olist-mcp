package admin

import (
	"maps"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Fields of the permission form. LevelField and FilterField name the field of
// one module and of one filter.
const (
	FieldAccounts = "accounts"
	FieldLevels   = "levels"
	// FieldDropFilters is the choice to remove the filters that the chosen
	// levels do not include.
	FieldDropFilters = "drop_filters"
)

const levelPrefix = "level."

// maxFilterLength is the longest fixed filter value, in characters.
const maxFilterLength = 256

// LevelField names the form field of the level of a module. Its value is a
// level as "<module>.<level>", or empty for no access.
func LevelField(module string) string { return levelPrefix + module }

// IsLevelField reports whether a LevelField wrote the name.
func IsLevelField(field string) bool { return strings.HasPrefix(field, levelPrefix) }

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
	if op.Scope().Supported() && op.Served() {
		return ""
	}
	return "This route is not available"
}

// PermissionDraft holds the chosen module levels and route filters.
type PermissionDraft struct {
	Accounts []string
	// Levels are the chosen levels as "<module>.<level>", one at most for a
	// module.
	Levels  []string
	Filters map[string]map[string][]string
	// Loaded are the accounts whose stored access the editor showed, and
	// Reviewed holds the revisions of what it showed.
	Loaded, Reviewed []string
	// DropFilters removes the filters of routes that the levels do not include.
	DropFilters bool
	Confirmed   string
}

// Selected previews the module grants, each with the filters of the routes that
// its level includes.
func (d PermissionDraft) Selected() []storage.ModuleGrant {
	grants := make([]storage.ModuleGrant, 0, len(d.Levels))
	for _, value := range slices.Compact(slices.Sorted(slices.Values(d.Levels))) {
		scope := catalog.ParseScope(value)
		grants = append(grants, storage.ModuleGrant{Module: scope.Module, Level: scope.Capability})
	}
	for operation, values := range d.Filters {
		i := slices.IndexFunc(grants, includesOperation(operation))
		if filters := enteredFilters(values); i >= 0 && len(filters) > 0 {
			if grants[i].FixedFilters == nil {
				grants[i].FixedFilters = map[string]map[string][]string{}
			}
			grants[i].FixedFilters[operation] = filters
		}
	}
	return grants
}

// includesOperation matches the grants whose level includes the operation.
func includesOperation(id string) func(storage.ModuleGrant) bool {
	op, known := catalog.ByID(id)
	return func(grant storage.ModuleGrant) bool { return known && grant.Scope().Includes(op.Scope()) }
}

// ExcludedFilter is an entered filter on a route that no chosen level includes.
type ExcludedFilter struct {
	Operation, Parameter string
	Values               []string
}

// Excluded returns the entered filters that the chosen levels do not include,
// by operation and parameter.
func (d PermissionDraft) Excluded() []ExcludedFilter {
	grants := d.Selected()
	var excluded []ExcludedFilter
	for _, operation := range slices.Sorted(maps.Keys(d.Filters)) {
		if slices.ContainsFunc(grants, includesOperation(operation)) {
			continue
		}
		filters := enteredFilters(d.Filters[operation])
		for _, name := range slices.Sorted(maps.Keys(filters)) {
			excluded = append(excluded, ExcludedFilter{operation, name, filters[name]})
		}
	}
	return excluded
}

// ExcludedFiltersError refuses a draft with filters on routes that its levels
// do not include. DropFilters accepts their removal.
type ExcludedFiltersError struct{ Filters []ExcludedFilter }

func (e *ExcludedFiltersError) Error() string { return e.form().Message }

// Unwrap shows the error on the choice that resolves it.
func (e *ExcludedFiltersError) Unwrap() error { return e.form() }

func (e *ExcludedFiltersError) form() FormError {
	names := make([]string, len(e.Filters))
	for i, filter := range e.Filters {
		name := filter.Operation
		if op, ok := catalog.ByID(name); ok {
			name = op.Summary
		}
		names[i] = name + " (" + filter.Parameter + ")"
	}
	return FormError{FieldDropFilters, "The chosen levels do not include these filters: " + strings.Join(names, ", ") + ". Raise the level, or remove the filters when you save."}
}

// Grants validates the draft and returns its module grants.
func (d PermissionDraft) Grants() ([]storage.ModuleGrant, error) {
	grants := d.Selected()
	for i := 1; i < len(grants); i++ {
		if grants[i].Module == grants[i-1].Module {
			return nil, FormError{FieldLevels, "Choose one level for each module."}
		}
	}
	if excluded := d.Excluded(); len(excluded) > 0 && !d.DropFilters {
		return nil, &ExcludedFiltersError{excluded}
	}
	for _, grant := range grants {
		if err := validateGrant(grant); err != nil {
			return nil, err
		}
	}
	return grants, nil
}

func validateGrant(grant storage.ModuleGrant) error {
	if !grant.Scope().Offered() {
		return FormError{FieldLevels, "A module level is unavailable. Reload the page."}
	}
	for _, id := range slices.Sorted(maps.Keys(grant.FixedFilters)) {
		if !includesOperation(id)(grant) {
			return FormError{FieldLevels, "A filter belongs to a route that the module level does not include."}
		}
		op, _ := catalog.ByID(id)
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
		read := catalog.Scope{Module: grant.Module, Capability: catalog.Read}
		if !grant.Scope().Includes(read) {
			continue
		}
		for _, op := range catalog.ScopeOperations(read) {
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
