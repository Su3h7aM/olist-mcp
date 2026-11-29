package admin

import (
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Fields of the permission form. FilterField names the field of one filter.
const (
	FieldAccounts   = "accounts"
	FieldOperations = "operations"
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

// Ungrantable returns the reason an operation cannot be granted. JSON reads
// and operations supported by the mirror write path are grantable.
func Ungrantable(op catalog.Operation) string {
	switch {
	case op.MirrorWrite():
		return ""
	case op.Method != http.MethodGet:
		return "this write is not supported yet"
	case !op.JSON:
		return "the response is not JSON"
	}
	return ""
}

// PermissionDraft is the permission form: operations, with their fixed
// filters, to grant on accounts.
type PermissionDraft struct {
	Accounts   []string
	Operations []string
	// Filters holds the entered filter values by operation ID and parameter.
	// Empty values set no filter.
	Filters map[string]map[string][]string
	// Loaded names the accounts whose stored access the editor showed, and
	// ReviewedFilters holds the revisions of the fixed filters it showed.
	Loaded          []string
	ReviewedFilters []string
	// Confirmed is the token of the plan that the operator confirmed.
	Confirmed string
}

// Selected returns one grant per chosen operation with the entered filters,
// in operation ID order, without checking them. It previews a draft.
func (d PermissionDraft) Selected() []storage.OperationGrant {
	var grants []storage.OperationGrant
	for _, id := range d.chosen() {
		grants = append(grants, storage.OperationGrant{OperationID: id, FixedFilters: enteredFilters(d.Filters[id])})
	}
	return grants
}

// chosen returns the operation IDs of the draft, sorted, each once.
func (d PermissionDraft) chosen() []string {
	return slices.Compact(slices.Sorted(slices.Values(d.Operations)))
}

// Grants checks the operations and filters of the draft and returns one grant
// per operation, in operation ID order. The error is a FormError.
func (d PermissionDraft) Grants() ([]storage.OperationGrant, error) {
	chosen := d.chosen()
	// A filter of an operation that is not chosen would be lost without a
	// word, and the operator would believe that it restricts something.
	for _, id := range slices.Sorted(maps.Keys(d.Filters)) {
		if slices.Contains(chosen, id) {
			continue
		}
		filters := enteredFilters(d.Filters[id])
		if len(filters) > 0 {
			name := slices.Sorted(maps.Keys(filters))[0]
			return nil, FormError{FilterField(id, name), "Select this operation, or clear its filter."}
		}
	}
	grants := d.Selected()
	for index, id := range chosen {
		op, ok := catalog.ByID(id)
		if !ok {
			return nil, FormError{FieldOperations, "An operation is not in the Olist catalog. Reload the page."}
		}
		if reason := Ungrantable(op); reason != "" {
			return nil, FormError{FieldOperations, op.Summary + " cannot be granted: " + reason + "."}
		}
		filters := enteredFilters(d.Filters[id])
		for _, name := range slices.Sorted(maps.Keys(filters)) {
			field := FilterField(id, name)
			for _, value := range filters[name] {
				if _, err := formText(field, value, maxFilterLength, ""); err != nil {
					return nil, err
				}
			}
			if err := policy.ValidateParameters(op, map[string][]string{name: filters[name]}); err != nil {
				return nil, FormError{field, filterRule(op, name)}
			}
		}
		grants[index].Method = op.Method
	}
	return grants, nil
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
func UnfilteredRoutes(grants []storage.OperationGrant) []Exposure {
	var lists, routes []catalog.Operation
	for _, grant := range grants {
		op, ok := catalog.ByID(grant.OperationID)
		if !ok || op.Method != http.MethodGet {
			continue
		}
		if op.List && len(grant.FixedFilters) > 0 {
			lists = append(lists, op)
		}
		if len(op.PathParams) > 0 {
			routes = append(routes, op)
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
