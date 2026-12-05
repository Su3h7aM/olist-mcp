package web

import (
	"net/url"
	"strconv"

	"github.com/a-h/templ"
)

// The filters of a list apply as soon as they change. A filter form is a plain
// GET form; these attributes make Datastar send it, and the server patches the
// list in place.

// applyFilters sends the form of a control to the list at path. A new request
// cancels the one before it.
func applyFilters(path string) string {
	return "@get(" + jsString(path) + ", {contentType: 'form'})"
}

// applyOnChange applies a choice, such as a select or a checkbox, at once.
func applyOnChange(path string) templ.Attributes {
	return templ.Attributes{"data-on:change": applyFilters(path)}
}

// applyOnType applies a typed field after a pause, and at once on Enter.
func applyOnType(path string) templ.Attributes {
	return templ.Attributes{
		"data-on:input__debounce.500ms": applyFilters(path),
		"data-on:keydown":               "evt.key === 'Enter' && (evt.preventDefault(), " + applyFilters(path) + ")",
	}
}

// clearFilters navigates to href in place and moves focus to the first filter
// control, because a clicked clear button becomes disabled.
func clearFilters(href, focus string) templ.Attributes {
	return templ.Attributes{"data-on:click": onPlainClick("document.getElementById(" + jsString(focus) + ").focus(), @get(" + jsString(href) + ")")}
}

// queryAddress returns path with values encoded as a query string when non-empty.
func queryAddress(path string, values url.Values) string {
	if len(values) == 0 {
		return path
	}
	return path + "?" + values.Encode()
}

// pageCursor reads a positive "before" cursor from values, returning 0 otherwise.
func pageCursor(values url.Values) int64 {
	before, err := strconv.ParseInt(values.Get("before"), 10, 64)
	if err != nil || before <= 0 {
		return 0
	}
	return before
}
