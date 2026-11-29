package web

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/a-h/templ"
)

// namedLimit is the largest number of operations of one level that the
// confirmation names at once.
const namedLimit = 4

// levelAccess is the access of one set of operations at one level.
type levelAccess struct {
	level     admin.Level
	resources []admin.ResourceAccess
	// total counts the operations of the catalog that can be granted at the
	// level.
	total int
}

func accessAt(resources []admin.Resource, chosen map[string]bool, level admin.Level) levelAccess {
	access := levelAccess{level: level, resources: admin.Access(resources, chosen, level)}
	for _, resource := range resources {
		access.total += len(resource.Grantable(level))
	}
	return access
}

func (a levelAccess) granted() int {
	var n int
	for _, resource := range a.resources {
		n += len(resource.Granted)
	}
	return n
}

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
		return count(len(a.resources), "resource")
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
		texts[i] = resource.Resource + " " + strconv.Itoa(len(resource.Granted))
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

// idSet indexes operation IDs.
func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

// operationName is the summary of an operation, or its ID when the catalog no
// longer has it.
func operationName(id string) string {
	if op, ok := catalog.ByID(id); ok {
		return op.Summary
	}
	return id
}

// brokenGrant names a grant that no longer works, with the reason.
func brokenGrant(id string) string {
	op, ok := catalog.ByID(id)
	if !ok {
		return id + " (not in the Olist catalog)"
	}
	return op.Summary + " (" + admin.Ungrantable(op) + ")"
}

func levelNoun(level admin.Level, n int) string {
	return count(n, string(level))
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

var levels = []admin.Level{admin.LevelRead, admin.LevelWrite, admin.LevelDelete}

// denialsByAccount holds the latest denial by Olist of each operation of each
// account.
type denialsByAccount map[string]map[string]time.Time

// of returns the denial of one operation on one account.
func (d denialsByAccount) of(operation, slug, name string) (denial, bool) {
	when, ok := d[slug][operation]
	return denial{operation: operation, account: name, date: when.UTC().Format(time.DateOnly)}, ok
}

// accessBlock is the accounts of a credential with equal access, and what that
// access is.
type accessBlock struct {
	accounts []accountAccess
	grants   []storage.OperationGrant
	levels   []levelAccess
	// filters are the grants with a fixed filter.
	filters []grantLine
	// broken are the granted operations that no longer work.
	broken  []string
	denials []denial
}

func (b accessBlock) slugs() []string {
	slugs := make([]string, len(b.accounts))
	for i, account := range b.accounts {
		slugs[i] = account.slug
	}
	return slugs
}

func (b accessBlock) names() []string {
	names := make([]string, len(b.accounts))
	for i, account := range b.accounts {
		names[i] = account.name
	}
	return names
}

// attention says in one line what of the block needs the operator: denials by
// Olist, routes that a fixed filter leaves open, and grants that no longer work.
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
		sentences = append(sentences, "1 grant no longer works.")
	case n > 1:
		sentences = append(sentences, count(n, "grant")+" no longer work.")
	}
	return strings.Join(sentences, " ")
}

// accessBlocks groups the accounts that have equal access, in the order of the
// accounts.
func accessBlocks(list []accountAccess, denials denialsByAccount) []accessBlock {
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
		chosen := map[string]bool{}
		var filtered []storage.OperationGrant
		for _, grant := range block.grants {
			chosen[grant.OperationID] = true
			if len(grant.FixedFilters) > 0 {
				filtered = append(filtered, grant)
			}
			if op, ok := catalog.ByID(grant.OperationID); !ok || admin.Ungrantable(op) != "" {
				block.broken = append(block.broken, grant.OperationID)
			}
			for _, account := range block.accounts {
				if refused, ok := denials.of(grant.OperationID, account.slug, account.name); ok {
					block.denials = append(block.denials, refused)
				}
			}
		}
		block.filters = grantLines(filtered)
		for _, level := range levels {
			block.levels = append(block.levels, accessAt(resources, chosen, level))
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
