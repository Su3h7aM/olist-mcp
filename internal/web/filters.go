package web

import "github.com/a-h/templ"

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
