package components

import (
	"fmt"
	"strings"

	"github.com/a-h/templ"
)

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

// state is the attributes that Input and Select share.
func (args InputArgs) state() templ.Attributes {
	attributes := templ.Attributes{}
	if args.DescribedBy != "" {
		attributes["aria-describedby"] = args.DescribedBy
	}
	if args.Invalid {
		attributes["aria-invalid"] = "true"
	}
	if args.Focus {
		attributes["data-init"] = "el.focus()"
	}
	return attributes
}

const inputBase = controlHeight + " file:text-foreground placeholder:text-muted-foreground selection:bg-primary selection:text-primary-foreground dark:bg-input/10 border-input flex w-full min-w-0 rounded-md border bg-background px-3 py-1 text-base text-foreground shadow-xs motion-safe:transition-[color,box-shadow] outline-none disabled:pointer-events-none disabled:cursor-not-allowed disabled:opacity-50 md:text-sm focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive"

// ButtonArgs and the variants follow DatastarUI components/button.
type ButtonArgs struct {
	Variant  string // default, destructive, outline, secondary, ghost, link
	Size     string // default, sm, icon
	Type     string
	Class    string
	Disabled bool
	// Icon names a symbol that stands before the content.
	Icon string
	// Label is the text of a button that has no more than text; else the
	// children are its content.
	Label      string
	Attributes templ.Attributes
}

type LinkButtonArgs struct {
	Href       templ.SafeURL
	Variant    string
	Size       string
	Class      string
	Icon       string
	Label      string
	Attributes templ.Attributes
}

const buttonBase = "inline-flex items-center justify-center gap-2 whitespace-nowrap rounded-md text-sm font-medium motion-safe:transition-[color,background-color,border-color,box-shadow,opacity] disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg:not([class*='size-'])]:size-4 shrink-0 [&_svg]:shrink-0 outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] aria-invalid:ring-destructive/20 dark:aria-invalid:ring-destructive/40 aria-invalid:border-destructive"

var buttonVariant = map[string]string{
	"default":     "bg-primary text-primary-foreground shadow-xs hover:bg-primary/90",
	"destructive": "bg-destructive-solid text-white shadow-xs hover:bg-destructive-solid/90 focus-visible:ring-destructive/20 dark:focus-visible:ring-destructive/40",
	"outline":     "border bg-background shadow-xs hover:bg-accent hover:text-accent-foreground dark:bg-input/10 dark:border-input dark:hover:bg-input/20 disabled:shadow-none disabled:text-muted-foreground dark:disabled:bg-transparent dark:disabled:border-border",
	"secondary":   "bg-secondary text-secondary-foreground shadow-xs hover:bg-secondary/80",
	"ghost":       "hover:bg-accent hover:text-accent-foreground dark:hover:bg-accent/50",
	"link":        "text-primary underline-offset-4 hover:underline",
}

var buttonSize = map[string]string{
	// A button is as high as an input, so a field and its button line up.
	"default": controlHeight + " px-3.5 py-2 has-[>svg]:px-3",
	"sm":      controlHeight + " gap-1.5 px-3 has-[>svg]:px-2.5",
	"icon":    IconControl,
}

func buttonClasses(variant, size, class string) string {
	if variant == "" {
		variant = "default"
	}
	if size == "" {
		size = "default"
	}
	return cn(buttonBase, buttonVariant[variant], buttonSize[size], class)
}

// Dialogs keep the look of DatastarUI components/dialog on the native <dialog>
// element. Shown as a modal, it makes the rest of the page inert, takes focus,
// closes on Escape and gives focus back to the control that opened it, so the
// dashboard needs no script of its own for it. styles/theme.css stops the page
// behind it from scrolling.

// DialogClose closes the dialog around the element that runs it.
const DialogClose = "el.closest('dialog').close()"

// showModal turns a dialog that the server sent open into a modal one. A
// browser that cannot do it keeps the dialog open in the page.
const showModal = "el.showModal && (el.removeAttribute('open'), el.showModal())"

// DialogOpen shows the dialog with the ID.
func DialogOpen(id string) string { return "document.getElementById('" + id + "').showModal()" }

// ModalArgs is a dialog. Open shows it as soon as it is in the page, after
// OnShow ran. A click on the backdrop closes it.
type ModalArgs struct {
	ID          string
	LabelledBy  string
	DescribedBy string
	Class       string
	Open        bool
	OnShow      string
	Attributes  templ.Attributes
}

func (args ModalArgs) init() string {
	if args.OnShow == "" {
		return showModal
	}
	return args.OnShow + "; " + showModal
}

// pickerState is the Datastar signal of one field picker. Its expressions
// name the signal $picker, so one Go constant serves every field.
type pickerState struct {
	key string
}

// newPickerState names the signal of a picker kind for the field id.
func newPickerState(kind, id string) pickerState {
	return pickerState{key: "_" + kind + "_" + strings.ReplaceAll(id, "-", "_")}
}

func (picker pickerState) expression(expression string) string {
	return strings.ReplaceAll(expression, "$picker", "$"+picker.key)
}

// signals declares the signal with its fields, such as calendarFields.
func (picker pickerState) signals(fields string) string {
	return fmt.Sprintf("{%s: {%s}}", picker.key, fields)
}

// pickerChoice is a choice in the grid of a picker popover: a day or a time.
const pickerChoice = controlHeight + " min-w-0 rounded-sm text-sm tabular-nums outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring aria-pressed:bg-primary aria-pressed:text-primary-foreground disabled:pointer-events-none disabled:opacity-50"

// pickerPopover is the surface of a field picker, placed by CSS under its field.
const pickerPopover = "field-picker-popover rounded-xl border bg-card p-3 text-foreground shadow-lg"
