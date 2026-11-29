package web

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// confirmation is the dialog that shows what a save changes before it saves.
type confirmation struct {
	token, title string
	// widens is set when the save lets the client do or read more.
	widens bool
	groups []changeGroup
}

// changeGroup is the accounts that a save changes in the same way.
type changeGroup struct {
	accounts       []string
	replaced       bool
	added, removed []levelAccess
	filters        []admin.FilterChange
	invalid        []string
	exposures      []exposureNote
}

func buildConfirmation(credential storage.Credential, accountList []storage.AccountSummary, plan admin.SavePlan) *confirmation {
	view := &confirmation{token: plan.Token, title: "Save these changes to " + credential.Name + "?"}
	resources := admin.Resources()
	// Accounts with the same change share one block, in the order of their names.
	index := map[string]int{}
	for _, account := range sortedAccounts(accountList) {
		at := slices.IndexFunc(plan.Accounts, func(change admin.AccountChange) bool { return change.Account == account.Slug })
		if at < 0 {
			continue
		}
		change := plan.Accounts[at]
		if change.AddsChanges() {
			view.title = "Let " + credential.Name + " change data in Olist?"
		}
		view.widens = view.widens || change.AddsChanges() || slices.ContainsFunc(change.Filters, admin.FilterChange.Changes)
		change.Account = ""
		// Strings, slices and booleans always marshal.
		key, _ := json.Marshal(change)
		if group, ok := index[string(key)]; ok {
			view.groups[group].accounts = append(view.groups[group].accounts, account.Name)
			continue
		}
		group := changeGroup{accounts: []string{account.Name}, replaced: change.Replaced, filters: change.Filters, invalid: change.Invalid, exposures: notesOf(change.Exposures)}
		// What can change data comes first.
		for _, level := range []admin.Level{admin.LevelDelete, admin.LevelWrite, admin.LevelRead} {
			if added := accessAt(resources, idSet(change.Added), level); added.granted() > 0 {
				group.added = append(group.added, added)
			}
			if removed := accessAt(resources, idSet(change.Removed), level); removed.granted() > 0 {
				group.removed = append(group.removed, removed)
			}
		}
		index[string(key)] = len(view.groups)
		view.groups = append(view.groups, group)
	}
	return view
}

// extent says how far an access that is too large to name reaches. The dialog
// asks about writes and filters; many reads need no list there.
func (a levelAccess) extent() string {
	if a.granted() == a.total {
		return "Every read, in every resource."
	}
	return "In " + count(len(a.resources), "resource") + "."
}

// filterValues writes the values of a fixed filter.
func filterValues(parameter string, values []string) string {
	return parameter + "=" + strings.Join(values, ", ")
}

// filterChangeTitle says what happens to a fixed filter.
func filterChangeTitle(change admin.FilterChange) string {
	switch {
	case len(change.Before) == 0:
		return "Adds a fixed filter"
	case len(change.After) > 0:
		return "Changes a fixed filter"
	case change.Granted:
		return "Removes a fixed filter"
	}
	return "Removes a fixed filter with its operation"
}
