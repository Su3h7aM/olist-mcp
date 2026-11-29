package components

// The dashboard spacing scale. Pages use these classes for every card
// section, field and action, so the left and right edges of all blocks line
// up and stacked actions form one column. The classes live in this package
// because the Tailwind build scans it.
const (
	// Gutter and Column make the page grid. The header and the content use
	// both, so the brand starts at the left edge of the card and Sign out
	// ends at its right edge at every width. Column is the width of a list,
	// the widest page: wide enough for columns on a large screen and still
	// short of the full width of an ultrawide one. Every main tab has it, so
	// nothing moves between tabs.
	Gutter = "px-4 sm:px-6"
	Column = "mx-auto w-full max-w-[90rem]"
	// FormPage narrows a page that is one form, so that fields and their text
	// stay easy to read. It starts at the left edge of the column.
	FormPage = "w-full max-w-3xl"
	// WideFormPage is a long form with choices side by side, in the middle of
	// the column.
	WideFormPage = "mx-auto w-full max-w-5xl"
	// WideDialog is the dialog of a detail that holds a long form: as wide as
	// WideFormPage, and as high as the window, so that its content can change
	// without a jump of the dialog. On a phone it takes the whole screen.
	WideDialog = "sm:max-w-5xl max-sm:[&:modal]:w-full max-sm:[&:modal]:max-w-full [&:modal]:h-dvh [&:modal]:max-h-full sm:[&:modal]:h-[calc(100dvh-3rem)]"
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
	Action = "w-full sm:w-40"
	// ActionRow puts an explanation on the left and its Action on the right.
	ActionRow = "flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between sm:gap-6"
	// Hint and Problem are the line under a field.
	Hint    = "text-xs text-muted-foreground"
	Problem = "text-xs text-destructive"
	// FilterAction is the button that ends a row of filters: as wide as its
	// place on a phone and a tablet, the width of an Action from lg up.
	FilterAction = "w-full lg:w-40"
	// IconControl is the size of a control that holds only an icon: square,
	// and as high as every other control (controlHeight).
	IconControl = "size-10"
)

// Every control is 40 px high at every width, so that controls in a row line up.
const controlHeight = "h-10"
