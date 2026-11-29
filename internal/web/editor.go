package web

import (
	"strconv"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/a-h/templ"
)

// denialRecovery says what the operator can do about a denial by Olist.
const denialRecovery = "Check the application permissions in Olist and authorize the account again."

// editorTitle names what the editor changes.
func editorTitle(loaded []accountChoice) string {
	switch len(loaded) {
	case 0:
		return "Add access"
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

// choiceAttributes make a button change the form: Datastar sends the form with
// it to the check, and without scripts it submits the form. The form then holds
// values that are not saved.
func choiceAttributes(path, id, choice string) templ.Attributes {
	return templ.Attributes{
		"id": id, "name": fieldChoice, "value": choice,
		"data-on:click__prevent": "el.form.toggleAttribute('data-dirty', true); " + postForm(path+"/permissions/check"),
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
	// zone is the level of the zone that holds the button.
	zone   admin.Level
	change admin.BulkChange
	// idle is set when the change would alter nothing.
	idle bool
}

// zoneButtons are the bulk changes of both zones. Writes and deletes have
// their own button, so one never brings the other.
func zoneButtons(selected selection) []zoneButton {
	reads, writes, deletes := selected.level(admin.LevelRead), selected.level(admin.LevelWrite), selected.level(admin.LevelDelete)
	button := func(id, label string, zone admin.Level, mode admin.BulkMode, idle bool, changed ...admin.Level) zoneButton {
		return zoneButton{id: id, label: label, zone: zone, change: admin.BulkChange{Mode: mode, Levels: changed}, idle: idle}
	}
	all := func(access levelAccess) string { return " (" + strconv.Itoa(access.total) + ")" }
	buttons := []zoneButton{
		button("choose-reads", "All reads", admin.LevelRead, admin.BulkSelect, reads.granted() == reads.total, admin.LevelRead),
		button("clear-reads", "No reads", admin.LevelRead, admin.BulkClear, reads.granted() == 0, admin.LevelRead),
		button("choose-writes", "All writes"+all(writes), admin.LevelWrite, admin.BulkSelect, writes.granted() == writes.total, admin.LevelWrite),
		button("choose-deletes", "All deletes"+all(deletes), admin.LevelWrite, admin.BulkSelect, deletes.granted() == deletes.total, admin.LevelDelete),
		button("clear-changes", "No changes", admin.LevelWrite, admin.BulkClear, writes.granted()+deletes.granted() == 0, admin.LevelWrite, admin.LevelDelete),
	}
	buttons[3].class = "text-destructive hover:text-destructive"
	// The third button of its zone takes the whole row of the two before it.
	buttons[4].class = "col-span-2"
	return buttons
}

// unsupportedNote says which resources take writes, while others have writes
// that cannot be granted.
func unsupportedNote(form permissionForm) string {
	var names []string
	for _, resource := range form.changes {
		names = append(names, resource.name)
	}
	for _, resource := range form.reads {
		for _, op := range resource.operations {
			if op.blocked != "" && op.level != admin.LevelRead {
				return "The Gateway supports writes only for " + joinNames(names) + ". Other writes show under their resource, in Read."
			}
		}
	}
	return ""
}

func levelTitle(level admin.Level) string {
	switch level {
	case admin.LevelDelete:
		return "Delete"
	case admin.LevelWrite:
		return "Write"
	}
	return "Read"
}
