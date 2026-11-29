package web

import (
	"slices"
	"strconv"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/a-h/templ"
)

// denialRecovery says what the operator can do about a denial by Olist.
const denialRecovery = "Check the application permissions in Olist and authorize the account again."

// editorAction names what the operator does in the editor.
func editorAction(loaded []accountChoice) string {
	if len(loaded) == 0 {
		return "Add access"
	}
	return "Edit access"
}

// editorTitle names what the editor changes.
func editorTitle(loaded []accountChoice) string {
	switch len(loaded) {
	case 0:
		return editorAction(loaded)
	case 1, 2:
		names := make([]string, len(loaded))
		for i, account := range loaded {
			names[i] = account.name
		}
		return "Edit access to " + joinNames(names)
	}
	return "Edit access to " + count(len(loaded), "account")
}

// copySources are the accounts whose access the form can load.
func copySources(list []accountChoice) []accountChoice {
	var sources []accountChoice
	for _, account := range list {
		if account.operations > 0 {
			sources = append(sources, account)
		}
	}
	return sources
}

// cancelAttributes leave the editor. In the dialog, Cancel shows the
// credential in its place; the form guard asks before changes are lost.
func cancelAttributes(form permissionForm, path string) templ.Attributes {
	attributes := templ.Attributes{}
	if form.dialog {
		attributes = openInDialog(path)
		attributes["data-leaves"] = true
	}
	return attributes
}

// choiceAttributes make a button change the form: Datastar sends the form with
// it to the check, and without scripts it submits the form. The form then holds
// values that are not saved.
func choiceAttributes(form permissionForm, path, id, choice string) templ.Attributes {
	return templ.Attributes{
		"id": id, "name": fieldChoice, "value": choice,
		"data-on:click__prevent": "el.form.toggleAttribute('data-dirty', true); " + form.post(path+"/permissions/check"),
	}
}

// idleChoice draws a button that would change nothing like a disabled one. It
// is not disabled, because that takes the focus away from the button that the
// operator just pressed.
const idleChoice = "aria-disabled:cursor-default aria-disabled:text-muted-foreground aria-disabled:opacity-50 aria-disabled:shadow-none aria-disabled:hover:bg-background aria-disabled:hover:text-muted-foreground"

func idleAttributes(attributes templ.Attributes, idle bool) templ.Attributes {
	if idle {
		attributes["aria-disabled"] = "true"
	}
	return attributes
}

// zoneButton is a bulk change of every resource.
type zoneButton struct {
	id, label, class string
	change           admin.BulkChange
	// idle is set when the change would alter nothing.
	idle bool
}

func newZoneButton(id, label string, mode admin.BulkMode, idle bool, changed ...admin.Level) zoneButton {
	return zoneButton{id: id, label: label, change: admin.BulkChange{Mode: mode, Levels: changed}, idle: idle}
}

// readButtons are the bulk changes of the read zone.
func readButtons(selected selection) []zoneButton {
	reads := selected.level(admin.LevelRead)
	return []zoneButton{
		newZoneButton("choose-reads", "Read all", admin.BulkSelect, reads.granted() == reads.total, admin.LevelRead),
		newZoneButton("clear-reads", "Clear reads", admin.BulkClear, reads.granted() == 0, admin.LevelRead),
	}
}

// changeButtons are the bulk changes of the writes and deletes. Each level has
// its own button, so one never brings the other.
func changeButtons(selected selection) []zoneButton {
	writes, deletes := selected.level(admin.LevelWrite), selected.level(admin.LevelDelete)
	all := func(label string, access levelAccess) string { return label + " (" + strconv.Itoa(access.total) + ")" }
	allDeletes := newZoneButton("choose-deletes", all("All deletes", deletes), admin.BulkSelect, deletes.granted() == deletes.total, admin.LevelDelete)
	allDeletes.class = "text-destructive hover:text-destructive"
	none := newZoneButton("clear-changes", "No changes", admin.BulkClear, writes.granted()+deletes.granted() == 0, admin.LevelWrite, admin.LevelDelete)
	// On a phone it takes the whole row under the two other buttons.
	none.class = "col-span-2"
	return []zoneButton{
		newZoneButton("choose-writes", all("All inserts and edits", writes), admin.BulkSelect, writes.granted() == writes.total, admin.LevelWrite),
		allDeletes,
		none,
	}
}

// splitFilters separates the filters that hold a value, or an error, from the
// empty ones.
func splitFilters(filters []filterChoice, problem admin.FormError) (set, empty []filterChoice) {
	for _, filter := range filters {
		if filter.value != "" || problem.Field == filter.field {
			set = append(set, filter)
		} else {
			empty = append(empty, filter)
		}
	}
	return set, empty
}

// granted returns the levels of which something is chosen.
func granted(list ...levelAccess) []levelAccess {
	return slices.DeleteFunc(slices.Clone(list), func(access levelAccess) bool { return access.granted() == 0 })
}

// unsupportedGroup is the operations that cannot be granted for one reason.
type unsupportedGroup struct {
	reason string
	names  []string
}

// unsupported groups the operations that cannot be granted by their reason, and
// counts them.
func unsupported(operations []operationChoice) ([]unsupportedGroup, int) {
	var groups []unsupportedGroup
	var n int
	for _, op := range operations {
		if op.blocked == "" {
			continue
		}
		n++
		at := slices.IndexFunc(groups, func(group unsupportedGroup) bool { return group.reason == op.blocked })
		if at < 0 {
			at = len(groups)
			groups = append(groups, unsupportedGroup{reason: op.blocked})
		}
		groups[at].names = append(groups[at].names, op.summary)
	}
	return groups, n
}

func levelTitle(level admin.Level) string {
	switch level {
	case admin.LevelDelete:
		return "Delete"
	case admin.LevelWrite:
		return "Insert or edit"
	}
	return "Read"
}
