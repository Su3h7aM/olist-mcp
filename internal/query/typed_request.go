package query

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"slices"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/vocabulary"
)

type readInput struct {
	readRequest
	Accounts []string `json:"accounts,omitempty"`
	Cursor   string   `json:"cursor,omitempty"`
}

func (r *TypedReader) Read(ctx context.Context, credential *policy.Credential, raw json.RawMessage, actions ReadActions) (ReadPage, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadTimeout)
	defer cancel()
	var header struct {
		Entity string          `json:"entity"`
		Offset json.RawMessage `json:"offset"`
	}
	_ = json.Unmarshal(raw, &header)
	var input readInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return ReadPage{}, invalidArgument(header.Entity, rejectedArgumentPath(raw), "Call describe for the argument names and types.", nil)
	}
	if input.Cursor != "" && header.Offset != nil {
		return ReadPage{}, invalidArgument(input.Entity, "offset", "Remove the offset when you use a cursor.", nil)
	}
	if input.Accounts != nil && len(input.Accounts) == 0 {
		return ReadPage{}, invalidArgument(input.Entity, "accounts", "Select at least one account or omit accounts.", nil)
	}
	if input.ID != 0 && len(input.Accounts) != 1 {
		return ReadPage{}, invalidArgument(input.Entity, "accounts", "Select one account when you use id.", nil)
	}
	if input.Limit == 0 {
		input.Limit = defaultSelectorLimit(input.ID != 0)
	}
	index := slices.IndexFunc(r.model.entities, func(e entityDescriptor) bool { return e.name == input.Entity })
	if index == -1 || r.model.entities[index].operationFor(input.ID) == "" {
		return ReadPage{}, unavailableReadEntity(input.Entity, r.ReadEntities(credential))
	}
	entity := r.model.entities[index]
	operation := entity.operationFor(input.ID)
	selected, err := policy.Authorize(credential, policy.Request{OperationID: operation, Accounts: input.Accounts})
	if err != nil {
		return ReadPage{}, deniedReadModule
	}
	if len(selected) > runtimeReadLimits.Accounts {
		return ReadPage{}, accountLimit(runtimeReadLimits.Accounts)
	}
	if actions.Authorize != nil {
		actions.Authorize(operation, selected)
	}
	grants := make([]readGrant, 0, len(selected))
	slugs := make(map[string]string, len(selected))
	accountScopes := make([]string, 0, len(selected))
	for _, account := range selected {
		id, err := actions.Resolve(ctx, account.Account)
		if err != nil {
			return ReadPage{}, err
		}
		slugs[id] = account.Account
		grant := readGrant{AccountID: id, AccountSlug: account.Account, ReadModules: make(map[string]bool), Fixed: make(map[string][]readPredicate)}
		scopes := credential.Accounts[account.Account]
		for scope := range scopes {
			if scope.Capability == catalog.Read {
				grant.ReadModules[scope.Module] = true
			}
		}
		for _, e := range r.model.entities {
			if e.module == "" || !grant.ReadModules[e.module] {
				continue
			}
			grant.Fixed[e.name] = e.fixedPredicates(scopes[catalog.Scope{Module: e.module, Capability: catalog.Read}])
		}
		grants = append(grants, grant)
		accountScopes = append(accountScopes, account.Account)
	}
	input.Accounts = accountScopes
	cursorValue := input.Cursor
	input.Cursor = ""
	scoped := input
	scoped.Offset = 0
	scope := cursorScope(credential, scoped, grants)
	cursor, err := r.parseCursor(cursorValue, scope)
	if err != nil {
		return ReadPage{}, err
	}
	if cursorValue != "" {
		input.After = &cursor.Key
	}
	return r.execute(ctx, input.readRequest, grants, slugs, cursor, scope, actions)
}

func (e entityDescriptor) operationFor(id int64) string {
	if id > 0 {
		return e.demand.operation
	}
	return e.listOperation
}

func cursorScope(credential *policy.Credential, input readInput, grants []readGrant) [32]byte {
	filters := make(map[string]map[string]policy.Grant, len(input.Accounts))
	for _, account := range input.Accounts {
		filters[account] = make(map[string]policy.Grant)
		for scope, grant := range credential.Accounts[account] {
			if scope.Capability == catalog.Read {
				filters[account][scope.String()] = grant
			}
		}
	}
	data, _ := json.Marshal(struct {
		Credential string
		Input      readInput
		Grants     []readGrant
		Filters    map[string]map[string]policy.Grant
	}{credential.ID, input, grants, filters})
	return sha256.Sum256(data)
}

// Use only filters with an equivalent predicate on a typed field. If a grant
// cannot be translated, the compiler refuses every query that touches it.
func (e entityDescriptor) fixedPredicates(grant policy.Grant) []readPredicate {
	if e.owner != nil {
		return nil
	}
	var predicates []readPredicate
	for _, operation := range []string{e.listOperation, e.demand.operation} {
		filters := grant[operation]
		if len(filters) == 0 {
			continue
		}
		op, _ := catalog.ByID(operation)
		if policy.ValidateParameters(op, filters) != nil {
			return []readPredicate{{}}
		}
		for _, name := range slices.Sorted(maps.Keys(filters)) {
			column := ""
			switch {
			case name == "situacao":
				column = "status"
			case name == "numero" && operation == e.listOperation && e.name == "orders":
				column = "order_number"
			case name == "codigo" && e.name == "contacts":
				column = "code"
			}
			i := slices.IndexFunc(e.fields, func(f fieldDescriptor) bool { return f.column == column })
			if i < 0 {
				return []readPredicate{{}}
			}
			field := e.fields[i]
			pred := readPredicate{Field: field.name, Operator: "eq"}
			if len(filters[name]) > 1 {
				pred.Operator = "in"
			}
			for _, value := range filters[name] {
				if field.enumScope != "" {
					var ok bool
					value, ok = vocabulary.English(vocabulary.Enum, field.enumScope, value)
					if !ok {
						return []readPredicate{{}}
					}
				}
				if field.enumScope == "" && field.kind == integer {
					pred.Values = append(pred.Values, json.RawMessage(value))
				} else {
					raw, _ := json.Marshal(value)
					pred.Values = append(pred.Values, raw)
				}
			}
			predicates = append(predicates, pred)
		}
	}
	return predicates
}

func hasModule(scopes map[catalog.Scope]policy.Grant, module string) bool {
	_, ok := scopes[catalog.Scope{Module: module, Capability: catalog.Read}]
	return module == "" || ok
}
