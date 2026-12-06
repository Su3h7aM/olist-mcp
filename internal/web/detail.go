package web

import (
	"net/http"

	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

// Page is a page of the dashboard: its content and, when one row of a list is
// open, the dialog over it. csrf is set only for a signed-in operator, and then
// the header shows Sign out and the dashboard navigates in place. refresh, when
// set, sends the browser to that URL from the same site (see callback).
// interactive loads Datastar and the dialog behavior.
type Page struct {
	Title string
	// Section marks the current entry of the main navigation.
	Section section
	Content templ.Component
	Detail  *Detail

	base, csrf, refresh string
	themeForm           themeForm
	interactive         bool
}

// Detail is one row of a list, shown in a dialog over it. Address is the
// address of the detail, Back that of its list, and Width sets a maximum-width
// class when it needs more space.
type Detail struct {
	Title, Address, Back, Width string
	Body                        templ.Component
}

// show writes a page of a signed-in operator.
func (d dashboard) show(w http.ResponseWriter, r *http.Request, current session, status int, page Page) error {
	page.base, page.csrf, page.interactive = d.base, current.csrf, true
	return render(w, r, status, layout(page))
}

// showDetail answers the address of a detail: a click in a list gets the dialog
// alone, a request from inside the dialog its new content, and a page load or a
// navigation the page of the list with the dialog, which list builds.
func (d dashboard) showDetail(w http.ResponseWriter, r *http.Request, current session, status int, view Detail, list Page) error {
	if sendDetail(w, r, view) {
		return nil
	}
	list.Detail = &view
	return d.show(w, r, current, status, list)
}

// sendDetail sends view into the page that the browser shows, and reports
// whether the request asks for that.
func sendDetail(w http.ResponseWriter, r *http.Request, view Detail) bool {
	switch {
	case inDialog(r):
		_ = replaceDetail(datastar.NewSSE(w, r), view)
	case opensDetail(r):
		openDetailDialog(w, r, view)
	default:
		return false
	}
	return true
}

// dialogHeader marks a request from inside the detail dialog. Its answer
// replaces the content of the open dialog.
const dialogHeader = "X-Detail-Dialog"

const dialogHeaders = "headers: {'" + dialogHeader + "': '1'}"

func inDialog(r *http.Request) bool { return datastarRequest(r) && r.Header.Get(dialogHeader) != "" }

// openInDialog makes a link inside the detail dialog show its page in the same
// dialog.
func openInDialog(href string) templ.Attributes {
	return templ.Attributes{"data-on:click": onPlainClick("@get(" + jsString(href) + ", {" + dialogHeaders + "})")}
}

// dialogPost is the Datastar action that sends the closest form from inside the
// detail dialog.
func dialogPost(path string) string {
	return post(path, "contentType: 'form', "+dialogHeaders)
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

// openDetailDialog opens view over the list, with its title for the browser.
func openDetailDialog(w http.ResponseWriter, r *http.Request, view Detail) {
	stream := datastar.NewSSE(w, r)
	if stream.PatchElementTempl(pageTitle(view.Title)) == nil {
		_ = stream.PatchElementTempl(detailOutlet(&view, false))
	}
}

func opensDetail(r *http.Request) bool {
	return datastarRequest(r) && r.Method == http.MethodGet && navigation(r) == ""
}

// replaceDetail puts another view in the open detail dialog.
func replaceDetail(stream *datastar.ServerSentEventGenerator, view Detail) error {
	if err := stream.PatchElementTempl(detailSwap(view), datastar.WithMode(datastar.ElementPatchModeReplace)); err != nil {
		return err
	}
	return stream.PatchElementTempl(pageTitle(view.Title))
}

// appendRows answers a Datastar request for the next page of a list: the rows
// go to the end of the list, and more replaces the link to the page after.
func appendRows(w http.ResponseWriter, r *http.Request, list string, rows, more templ.Component) {
	stream := datastar.NewSSE(w, r)
	if stream.PatchElementTempl(rows, datastar.WithSelector(list), datastar.WithMode(datastar.ElementPatchModeAppend)) == nil {
		_ = stream.PatchElementTempl(more)
	}
}
