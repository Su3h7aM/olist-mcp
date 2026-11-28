package components

// The dashboard spacing scale. Pages use these classes for every card
// section, field and action, so the left and right edges of all blocks line
// up and stacked actions form one column. The classes live in this package
// because the Tailwind build scans it.
const (
	// Gutter and Column make the page grid. The header and the content use
	// both, so the brand starts at the left edge of the card and Sign out
	// ends at its right edge at every width.
	Gutter = "px-4 sm:px-6"
	Column = "mx-auto w-full max-w-2xl"
	// Section is the padding of each card section; sections after the first
	// add Separated.
	Section   = "px-4 py-5 sm:px-6"
	Separated = "border-t"
	// Row is a list row that is one link.
	Row = "px-4 py-3 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset sm:px-6"
	// Field stacks a label, its control and the hint or error line.
	Field = "grid content-start gap-2"
	// Action is the width of every action button: full width on a phone,
	// one shared width from sm up, so buttons in a column share both edges.
	Action = "w-full sm:w-44"
	// ActionRow puts an explanation on the left and its Action on the right.
	ActionRow = "flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between sm:gap-6"
	// Hint and Problem are the line under a field.
	Hint    = "text-xs text-muted-foreground"
	Problem = "text-xs text-destructive"
)
