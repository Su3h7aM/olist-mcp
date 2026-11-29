package web

import (
	"strconv"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
)

// namedReads is the largest read access that shows each operation by name. A
// larger one shows how much of each resource it covers. Writes and deletes
// always show by name.
const namedReads = 8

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

// summarized tells whether the operations are too many to name.
func (a levelAccess) summarized() bool { return a.level == admin.LevelRead && a.granted() > namedReads }

// counts says how much of each resource the access covers.
func (a levelAccess) counts() string {
	texts := make([]string, len(a.resources))
	for i, resource := range a.resources {
		texts[i] = resource.Resource + " " + strconv.Itoa(len(resource.Granted)) + " of " + strconv.Itoa(resource.Total)
	}
	return strings.Join(texts, " · ")
}

// allOf is the smallest complete resource that shows as "all N" instead of its
// operation names.
const allOf = 4

// whole tells whether the access names no operation of a resource because it
// covers all of them.
func whole(resource admin.ResourceAccess) bool {
	return len(resource.Granted) == resource.Total && resource.Total >= allOf
}

// operationNames names the granted operations of one resource.
func operationNames(resource admin.ResourceAccess) string {
	if whole(resource) {
		return "all " + strconv.Itoa(resource.Total)
	}
	names := make([]string, len(resource.Granted))
	for i, op := range resource.Granted {
		names[i] = op.Summary
	}
	return strings.Join(names, " · ")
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
