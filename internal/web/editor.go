package web

import (
	"slices"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/a-h/templ"
)

// excludedRecovery says what resolves a save with filters that the levels do
// not include. The notice above it already names the filters.
const excludedRecovery = "Not saved. Raise the level, or remove these filters when you save."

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

// bulkChoice is a button that sets every module.
type bulkChoice struct {
	id, label, value string
	destructive      bool
	// idle is set when the change would alter nothing.
	idle bool
}

func (c bulkChoice) class() string {
	if c.destructive {
		return idleChoice + " text-destructive hover:text-destructive"
	}
	return idleChoice
}

// bulkChoices are the buttons for no access and for each level; chosen are the
// levels that the form holds.
func bulkChoices(chosen []string) []bulkChoice {
	current := slices.Sorted(slices.Values(chosen))
	choices := []bulkChoice{{id: "bulk-" + choiceNone, label: "None", value: choiceLevel + choiceNone, idle: len(current) == 0}}
	for _, level := range levels {
		every := slices.Sorted(slices.Values(admin.EveryModule(level)))
		choices = append(choices, bulkChoice{
			id: "bulk-" + string(level), label: levelTitle(level), value: choiceLevel + string(level),
			destructive: level == admin.LevelDelete, idle: slices.Equal(current, every),
		})
	}
	return choices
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
		return "Insert/edit"
	}
	return "Read"
}
