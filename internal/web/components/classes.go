package components

import (
	"strings"
)

// cn joins class lists. DatastarUI merges them with tailwind-merge; the
// dashboard passes only extra classes that do not conflict with the base
// ones, so a plain join is enough and saves a dependency.
func cn(parts ...string) string {
	return strings.Join(strings.Fields(strings.Join(parts, " ")), " ")
}

// signal turns a component ID into a Datastar signal name, as DatastarUI
// utils.Signals does.
func signal(id string) string {
	return strings.ReplaceAll(id, "-", "_")
}
