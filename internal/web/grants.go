package web

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// grantLine describes one granted operation in words.
type grantLine struct {
	tag, summary string
	filters      []string
}

// grantLines describes grants, by tag and summary. An operation that a newer
// catalog no longer has shows its ID: the Gateway refuses it.
func grantLines(grants []storage.OperationGrant) []grantLine {
	lines := make([]grantLine, 0, len(grants))
	for _, grant := range grants {
		line := grantLine{summary: grant.OperationID + " (not in the catalog)", filters: filterTexts(grant.FixedFilters)}
		if op, ok := catalog.ByID(grant.OperationID); ok {
			line.tag, line.summary = op.Tag, op.Summary
		}
		lines = append(lines, line)
	}
	slices.SortStableFunc(lines, func(a, b grantLine) int {
		return cmp.Or(strings.Compare(a.tag, b.tag), strings.Compare(a.summary, b.summary))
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
// filter, with the accounts where that happens. Accounts is empty when the
// note is about one set of grants.
type exposureNote struct {
	list     string
	routes   []string
	accounts []string
}

func exposureNotes(grants []storage.OperationGrant) []exposureNote {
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

// accessNotes are the notes of several accounts. Accounts with the same
// exposure share one note.
func accessNotes(access []accountAccess) []exposureNote {
	var notes []exposureNote
	for _, account := range access {
		for _, note := range exposureNotes(account.grants) {
			at := slices.IndexFunc(notes, func(other exposureNote) bool {
				return other.list == note.list && slices.Equal(other.routes, note.routes)
			})
			if at < 0 {
				at = len(notes)
				notes = append(notes, note)
			}
			notes[at].accounts = append(notes[at].accounts, account.name)
		}
	}
	return notes
}

// quoted joins names in quotation marks.
func quoted(names []string) string {
	return "“" + strings.Join(names, "”, “") + "”"
}
