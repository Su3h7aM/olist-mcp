package web

import (
	"cmp"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/a-h/templ"
)

// Words of the access views.
const (
	// namedLimit is the largest number of operations of one level that the
	// confirmation names at once.
	namedLimit = 4
	// excludedRecovery says what resolves a save with filters that the levels
	// do not include. The notice above it already names the filters.
	excludedRecovery = "Not saved. Raise the level, or remove these filters when you save."
	// denialRecovery says what the operator can do about a denial by Olist.
	denialRecovery = "Check the application permissions in Olist and authorize the account again."
)

// levelAccess is the access of one set of operations at one level.
type levelAccess struct {
	level     admin.Level
	resources []admin.ResourceAccess
	// total counts the operations of the catalog that can be granted at the
	// level.
	total int
}

// accessLevels is what the chosen capabilities give at each level, in the
// order of levels.
func accessLevels(resources []admin.Resource, chosen map[string]bool) []levelAccess {
	result := make([]levelAccess, len(levels))
	for i, level := range levels {
		result[i] = levelAccess{level: level, resources: admin.Access(resources, chosen, level)}
		for _, resource := range resources {
			if len(resource.Grantable(level)) > 0 {
				result[i].total++
			}
		}
	}
	return result
}

func (a levelAccess) granted() int { return len(a.resources) }

// complete tells whether the access covers every operation of its level.
func (a levelAccess) complete() bool { return a.granted() == a.total }

// summarized tells whether the operations are too many to name at once.
func (a levelAccess) summarized() bool { return a.granted() > namedLimit }

// part is the share of a level that the access covers.
func (a levelAccess) part() string {
	return strconv.Itoa(a.granted()) + " of " + strconv.Itoa(a.total)
}

// where names the resources of the access, or counts them.
func (a levelAccess) where() string {
	if len(a.resources) > 2 {
		return count(len(a.resources), "module")
	}
	names := make([]string, len(a.resources))
	for i, resource := range a.resources {
		names[i] = resource.Resource
	}
	return joinNames(names)
}

// counts says how many operations of each resource the access holds.
func (a levelAccess) counts() string {
	texts := make([]string, len(a.resources))
	for i, resource := range a.resources {
		texts[i] = resource.Resource
	}
	return strings.Join(texts, " · ")
}

// operationNames names operations by their summaries.
func operationNames(operations []catalog.Operation) []string {
	names := make([]string, len(operations))
	for i, op := range operations {
		names[i] = op.Summary
	}
	return names
}

// operationName is the summary of an operation, or its ID when the catalog no
// longer has it.
func operationName(id string) string {
	if op, ok := catalog.ByID(id); ok {
		return op.Summary
	}
	return id
}

// brokenGrant names a stored level that is no longer offered.
func brokenGrant(id string) string {
	scope := catalog.ParseScope(id)
	if name := catalog.ModuleLabel(scope.Module); name != "" {
		return name + " · " + levelTitle(scope.Capability)
	}
	return id
}

func levelNoun(level admin.Level, n int) string {
	switch level {
	case admin.LevelWrite:
		return count(n, "module") + " with insert/edit access"
	case admin.LevelDelete:
		return count(n, "module") + " with delete access"
	default:
		return count(n, "module") + " with read access"
	}
}

// count writes a number with its noun.
func count(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.Itoa(n) + " " + noun
}

// joinNames writes names as a list in a sentence.
func joinNames(names []string) string {
	if len(names) < 3 {
		return strings.Join(names, " and ")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func levelTitle(level admin.Level) string {
	switch level {
	case admin.LevelDelete:
		return "Delete"
	case admin.LevelWrite:
		return "Insert/edit"
	}
	return "Read"
}

var levels = []admin.Level{admin.LevelRead, admin.LevelWrite, admin.LevelDelete}

// denial is the latest refusal by Olist of one operation on one account.
type denial struct {
	operation, account string
	at                 time.Time
}

// idSet indexes operation IDs.
func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// denialsByAccount holds the latest denial by Olist of each operation of each
// account.
type denialsByAccount map[string]map[string]time.Time

// among returns the denials of the operations on the accounts.
func (d denialsByAccount) among(operations []catalog.Operation, list []accountView) []denial {
	var found []denial
	for _, op := range operations {
		for _, account := range list {
			if refused, ok := d.of(op.ID, account.slug, account.name); ok {
				found = append(found, refused)
			}
		}
	}
	return found
}

// of returns the denial of one operation on one account.
func (d denialsByAccount) of(operation, slug, name string) (denial, bool) {
	when, ok := d[slug][operation]
	return denial{operation: operation, account: name, at: when}, ok
}

// accountView is one account as the access of a credential sees it.
type accountView struct {
	slug, name string
	// shared is set when another account has the same name.
	shared, checked bool
	status          accounts.Status
	grants          []storage.ModuleGrant
}

// accountViews lists every account, by name, with the grants of the credential.
func accountViews(credential storage.Credential, list []storage.AccountSummary) []accountView {
	var result []accountView
	shared := sharedNames(list, accountName)
	for _, account := range sortedAccounts(list) {
		result = append(result, accountView{slug: account.Slug, name: account.Name, shared: shared[strings.ToLower(account.Name)], status: account.Status, grants: admin.GrantsOf(credential, account.Slug)})
	}
	return result
}

// accessBlock is the accounts of a credential with equal access, and what that
// access is.
type accessBlock struct {
	accounts []accountView
	grants   []storage.ModuleGrant
	levels   []levelAccess
	// filters are the grants with a fixed filter.
	filters []grantLine
	// broken are the stored levels that are no longer offered, as scope IDs.
	broken  []string
	denials []denial
}

func (b accessBlock) each(of func(accountView) string) []string {
	result := make([]string, len(b.accounts))
	for i, account := range b.accounts {
		result[i] = of(account)
	}
	return result
}

func (b accessBlock) slugs() []string {
	return b.each(func(account accountView) string { return account.slug })
}

func (b accessBlock) names() []string {
	return b.each(func(account accountView) string { return account.name })
}

// attention says in one line what of the block needs the operator: denials by
// Olist, routes that a fixed filter leaves open, and levels that are no longer
// offered.
// It is empty when nothing does.
func (b accessBlock) attention() string {
	var sentences []string
	denied := map[string]bool{}
	for _, refused := range b.denials {
		denied[refused.operation] = true
	}
	if len(denied) > 0 {
		sentences = append(sentences, "Olist denied "+count(len(denied), "operation")+".")
	}
	var open int
	for _, note := range exposureNotes(b.grants) {
		open += len(note.routes)
	}
	if open > 0 {
		sentences = append(sentences, "A filter leaves "+count(open, "route")+" open.")
	}
	switch n := len(b.broken); {
	case n == 1:
		sentences = append(sentences, "1 level is no longer offered.")
	case n > 1:
		sentences = append(sentences, count(n, "level")+" are no longer offered.")
	}
	return strings.Join(sentences, " ")
}

// accessBlocks groups the accounts that have equal access, in the order of the
// accounts.
func accessBlocks(list []accountView, denials denialsByAccount) []accessBlock {
	var blocks []accessBlock
	for _, account := range list {
		at := slices.IndexFunc(blocks, func(block accessBlock) bool { return admin.SameAccess(block.grants, account.grants) })
		if at < 0 {
			at = len(blocks)
			blocks = append(blocks, accessBlock{grants: account.grants})
		}
		blocks[at].accounts = append(blocks[at].accounts, account)
	}
	resources := admin.Resources()
	for i := range blocks {
		block := &blocks[i]
		for _, grant := range block.grants {
			if !grant.Scope().Offered() {
				block.broken = append(block.broken, grant.Scope().String())
			}
		}
		block.filters = grantLines(block.grants)
		block.levels = accessLevels(resources, admin.Included(block.grants))
		for _, access := range block.levels {
			for _, resource := range access.resources {
				block.denials = append(block.denials, denials.among(resource.Granted, block.accounts)...)
			}
		}
	}
	return blocks
}

// resourceNames are the granted operations of one resource, by level.
type resourceNames struct {
	name   string
	levels []namesAt
}

type namesAt struct {
	level admin.Level
	names []string
}

// byResource turns an access by level into the names of each resource, in the
// order of the resources.
func byResource(access []levelAccess) []resourceNames {
	var joined []resourceNames
	for _, resource := range admin.Resources() {
		found := resourceNames{name: resource.Name}
		for _, level := range access {
			for _, granted := range level.resources {
				if granted.Resource == resource.Name {
					found.levels = append(found.levels, namesAt{level: level.level, names: operationNames(granted.Granted)})
				}
			}
		}
		if len(found.levels) > 0 {
			joined = append(joined, found)
		}
	}
	return joined
}

// editorAddress opens the editor of the credential at path with the accounts.
func editorAddress(path string, slugs ...string) string {
	if len(slugs) == 0 {
		return path + "/permissions"
	}
	return path + "/permissions?" + url.Values{"account": slugs}.Encode()
}

// editAttributes name a link to the editor and open it in the dialog.
func editAttributes(address, label string) templ.Attributes {
	attributes := openInDialog(address)
	attributes["aria-label"] = label
	return attributes
}

// grantLine describes the fixed filters of one granted operation.
type grantLine struct {
	resource, summary string
	filters           []string
}

// grantLines describes grants, by tag and summary. An operation that a newer
// catalog no longer has shows its ID: the Gateway refuses it.
func grantLines(grants []storage.ModuleGrant) []grantLine {
	lines := make([]grantLine, 0, len(grants))
	for _, grant := range grants {
		for id, filters := range grant.FixedFilters {
			line := grantLine{resource: catalog.ModuleLabel(grant.Module), summary: operationName(id), filters: filterTexts(filters)}
			lines = append(lines, line)
		}
	}
	slices.SortStableFunc(lines, func(a, b grantLine) int {
		return cmp.Or(strings.Compare(a.resource, b.resource), strings.Compare(a.summary, b.summary))
	})
	return lines
}

// filterTexts writes fixed filters as "name=value, value", by name.
func filterTexts(filters map[string][]string) []string {
	var texts []string
	for _, name := range slices.Sorted(maps.Keys(filters)) {
		texts = append(texts, name+"="+strings.Join(filters[name], ", "))
	}
	return texts
}

// exposureNote names a filtered list and the granted routes that read past its
// filter.
type exposureNote struct {
	list   string
	routes []string
}

func exposureNotes(grants []storage.ModuleGrant) []exposureNote {
	return notesOf(admin.UnfilteredRoutes(grants))
}

// notesOf groups exposures by the filtered list.
func notesOf(exposures []admin.Exposure) []exposureNote {
	var notes []exposureNote
	for _, exposure := range exposures {
		at := slices.IndexFunc(notes, func(note exposureNote) bool { return note.list == exposure.List.Summary })
		if at < 0 {
			at = len(notes)
			notes = append(notes, exposureNote{list: exposure.List.Summary})
		}
		notes[at].routes = append(notes[at].routes, exposure.Route.Summary)
	}
	return notes
}

// quoted joins names in quotation marks.
func quoted(names []string) string {
	return "“" + strings.Join(names, "”, “") + "”"
}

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
		added, removed := accessLevels(resources, idSet(change.Added())), accessLevels(resources, idSet(change.Removed()))
		slices.Reverse(added)
		slices.Reverse(removed)
		group.added, group.removed = grantedLevels(added), grantedLevels(removed)
		index[string(key)] = len(view.groups)
		view.groups = append(view.groups, group)
	}
	return view
}

// extent says how far an access that is too large to name reaches. The dialog
// asks about writes and filters; many reads need no list there.
func (a levelAccess) extent() string {
	if a.complete() {
		return "Read access in every module."
	}
	return "In " + count(len(a.resources), "module") + "."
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

// grantedLevels returns the levels of which something is chosen.
func grantedLevels(list []levelAccess) []levelAccess {
	return slices.DeleteFunc(slices.Clone(list), func(access levelAccess) bool { return access.granted() == 0 })
}
