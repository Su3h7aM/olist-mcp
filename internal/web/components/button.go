package components

import "github.com/a-h/templ"

// ButtonArgs and the variants follow DatastarUI components/button.
type ButtonArgs struct {
	Variant    string // default, destructive, outline, secondary, ghost, link
	Size       string // default, sm, icon
	Type       string
	Class      string
	Disabled   bool
	Attributes templ.Attributes
}

type LinkButtonArgs struct {
	Href       templ.SafeURL
	Variant    string
	Size       string
	Class      string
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
