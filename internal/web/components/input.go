package components

import "github.com/a-h/templ"

// InputArgs follows DatastarUI components/input. Invalid sets aria-invalid,
// which the base classes style, and Focus moves focus to the field when it
// appears.
type InputArgs struct {
	ID           string
	Name         string
	Type         string
	Value        string
	Placeholder  string
	Autocomplete string
	DescribedBy  string
	Required     bool
	Invalid      bool
	Focus        bool
	Class        string
	Icon         templ.Component
	Control      templ.Component
	Attributes   templ.Attributes
}

const inputBase = controlHeight + " file:text-foreground placeholder:text-muted-foreground selection:bg-primary selection:text-primary-foreground dark:bg-input/10 border-input flex w-full min-w-0 rounded-md border bg-background px-3 py-1 text-base text-foreground shadow-xs motion-safe:transition-[color,box-shadow] outline-none disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 md:text-sm focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive"
