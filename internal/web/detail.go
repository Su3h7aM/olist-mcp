package web

import (
	"net/http"

	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

// rowDetail is one row of a list, shown in a dialog over it. url is the address of
// the detail and back is the address of its list.
type rowDetail struct {
	title, url, back string
	body             templ.Component
}

// openDetail makes a link fetch its detail into the page, so the list, its
// filters and a live view stay as they are.
func openDetail(href string) templ.Attributes {
	return templ.Attributes{"data-on:click": onPlainClick("@get(" + jsString(href) + ")")}
}

// onPlainClick runs a Datastar action instead of following a link. A click with
// another button or a modifier key stays with the browser.
func onPlainClick(action string) string {
	return "evt.button === 0 && !evt.ctrlKey && !evt.metaKey && !evt.shiftKey && !evt.altKey && (evt.preventDefault(), " + action + ")"
}

// listAddress gives the browser the address of a list that changed in place. An
// open dialog has its own address, so then the list gets it when the dialog
// closes.
func listAddress(address string) string {
	return "const open = document.getElementById('detail-dialog'); open ? open.dataset.back = " + jsString(address) +
		" : history.replaceState(null, '', " + jsString(address) + ")"
}

// showDetail answers the address of a detail: a click in a list gets the dialog
// alone, a page load gets the list that holds the dialog, which page writes.
func (d dashboard) showDetail(w http.ResponseWriter, r *http.Request, view rowDetail, page func(dialog templ.Component)) {
	d.datastarPolicy(w)
	if datastarRequest(r) && r.Method == http.MethodGet {
		_ = datastar.NewSSE(w, r).PatchElementTempl(detailOutlet(detailDialog(view, false)))
		return
	}
	page(detailDialog(view, true))
}

// appendRows answers a Datastar request for the next page of a list: the rows
// go to the end of the list, and more replaces the link to the page after.
func appendRows(w http.ResponseWriter, r *http.Request, list string, rows, more templ.Component) {
	stream := datastar.NewSSE(w, r)
	if stream.PatchElementTempl(rows, datastar.WithSelector(list), datastar.WithMode(datastar.ElementPatchModeAppend)) == nil {
		_ = stream.PatchElementTempl(more)
	}
}
