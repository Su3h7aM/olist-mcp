package admin

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// SavePlan is what a permission save changes on the stored grants.
type SavePlan struct {
	// Accounts are the drafted accounts whose access changes, by slug.
	Accounts []AccountChange
	// Token identifies the plan: a draft that holds it confirms exactly these
	// changes.
	Token string
}

// AccountChange is the difference that a save makes on one account.
type AccountChange struct {
	Account string
	// Replaced marks stored access that the editor did not show.
	Replaced bool
	// Added and Removed are the IDs of module capabilities that can be granted.
	Added, Removed []string
	// Invalid are removed module capabilities that are unavailable.
	Invalid []string
	// Filters are the fixed filters that change.
	Filters []FilterChange
	// Exposures are the routes that read past a fixed filter only after the
	// save. They follow from the other changes, so the token leaves them out.
	Exposures []Exposure `json:"-"`
}

// FilterChange is one fixed filter before and after a save. Before is empty for
// a new filter and After for a removed one.
type FilterChange struct {
	Operation, Parameter string
	Before, After        []string
	// Granted tells that the operation stays granted, so the change alters what
	// the credential reads with it.
	Granted bool
}

// Changes reports whether the operation of a stored filter stays granted while
// the filter changes or goes away. A new filter only restricts.
func (f FilterChange) Changes() bool { return f.Granted && len(f.Before) > 0 }

// sensitive tells whether the operator must confirm the change of one account:
// it adds a write or a delete, changes a fixed filter of a route that
// stays granted, replaces access that the editor did not show, or removes a
// grant that no longer works.
func (c AccountChange) sensitive() bool {
	return c.Replaced || len(c.Invalid) > 0 || c.AddsChanges() || slices.ContainsFunc(c.Filters, FilterChange.Changes)
}

// AddsChanges tells whether the account gets a new write or delete.
func (c AccountChange) AddsChanges() bool {
	return slices.ContainsFunc(c.Added, func(id string) bool {
		return catalog.ParseScope(id).Capability != LevelRead
	})
}

// NeedsConfirmation tells whether the save waits for the operator.
func (p SavePlan) NeedsConfirmation() bool {
	return slices.ContainsFunc(p.Accounts, AccountChange.sensitive)
}

// filterRevisions names the stored filters that the plan changes, in the form
// that the store checks. A confirmed plan showed each of them.
func (p SavePlan) filterRevisions(credentialID string) []string {
	var revisions []string
	for _, account := range p.Accounts {
		for _, filter := range account.Filters {
			if len(filter.Before) > 0 {
				revisions = append(revisions, storage.FixedFilterRevision(credentialID, account.Account, filter.Operation, filter.Parameter, filter.Before))
			}
		}
	}
	return revisions
}

// ConfirmationError refuses a save until the draft confirms its plan.
type ConfirmationError struct{ Plan SavePlan }

func (e *ConfirmationError) Error() string { return "admin: confirm the permission change" }

// GrantsOf returns the grants of a credential on one account.
func GrantsOf(credential storage.Credential, slug string) []storage.ModuleGrant {
	var grants []storage.ModuleGrant
	for _, grant := range credential.Grants {
		if grant.AccountSlug == slug {
			grants = append(grants, grant)
		}
	}
	return grants
}

// planSave compares the stored grants of the accounts with the grants that a
// save gives each of them. loaded are the accounts whose stored access the
// editor showed.
func planSave(credential storage.Credential, slugs []string, grants []storage.ModuleGrant, loaded []string) SavePlan {
	var plan SavePlan
	for _, slug := range slugs {
		stored := GrantsOf(credential, slug)
		if SameAccess(stored, grants) {
			continue
		}
		change := accountChange(stored, grants)
		change.Account = slug
		change.Replaced = len(stored) > 0 && !slices.Contains(loaded, slug)
		plan.Accounts = append(plan.Accounts, change)
	}
	// Strings, slices and booleans always marshal.
	raw, _ := json.Marshal(struct {
		Credential string
		Accounts   []AccountChange
	}{credential.ID, plan.Accounts})
	hash := sha256.Sum256(raw)
	plan.Token = hex.EncodeToString(hash[:])
	return plan
}

func accountChange(stored, next []storage.ModuleGrant) AccountChange {
	var change AccountChange
	before, after := filtersByScope(stored), filtersByScope(next)
	for _, id := range slices.Sorted(maps.Keys(after)) {
		if _, ok := before[id]; !ok {
			change.Added = append(change.Added, id)
		}
	}
	for _, id := range slices.Sorted(maps.Keys(before)) {
		if _, ok := after[id]; ok {
			continue
		}
		if catalog.ParseScope(id).Offered() {
			change.Removed = append(change.Removed, id)
		} else {
			change.Invalid = append(change.Invalid, id)
		}
	}
	change.Filters = filterChanges(filtersByOperation(stored), filtersByOperation(next), after)
	change.Exposures = newExposures(stored, next)
	return change
}

func filterChanges(before, after map[string]map[string][]string, selected map[string]map[string]map[string][]string) []FilterChange {
	type key struct{ operation, parameter string }
	keys := map[key]bool{}
	for _, filters := range []map[string]map[string][]string{before, after} {
		for operation, values := range filters {
			for parameter := range values {
				keys[key{operation, parameter}] = true
			}
		}
	}
	var changes []FilterChange
	for _, k := range slices.SortedFunc(maps.Keys(keys), func(a, b key) int {
		return cmp.Or(strings.Compare(a.operation, b.operation), strings.Compare(a.parameter, b.parameter))
	}) {
		old, updated := before[k.operation][k.parameter], after[k.operation][k.parameter]
		if slices.Equal(old, updated) {
			continue
		}
		op, ok := catalog.ByID(k.operation)
		_, granted := selected[op.Scope().String()]
		granted = ok && granted
		changes = append(changes, FilterChange{Operation: k.operation, Parameter: k.parameter, Before: old, After: updated, Granted: granted})
	}
	return changes
}

func newExposures(stored, next []storage.ModuleGrant) []Exposure {
	old := UnfilteredRoutes(stored)
	return slices.DeleteFunc(UnfilteredRoutes(next), func(exposure Exposure) bool {
		return slices.ContainsFunc(old, func(other Exposure) bool {
			return other.List.ID == exposure.List.ID && other.Route.ID == exposure.Route.ID
		})
	})
}
