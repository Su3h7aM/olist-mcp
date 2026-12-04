package components

import (
	"fmt"
	"strings"
)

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
