package web

import (
	"net/http"

	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

// rowDetail is one row of a list, shown in a dialog over it. url is the address of
// the detail, back is the address of its list, and width sets its maximum-width
// class when it needs more space.
type rowDetail struct {
	title, url, back string
	width            string
	body             templ.Component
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

// showDetail answers the address of a detail: a click in a list gets the dialog
// alone, with its title for the browser. A page load or a navigation gets the
// list that holds the dialog, which full writes. A request from inside the
// dialog gets its new content.
func (d dashboard) showDetail(w http.ResponseWriter, r *http.Request, view rowDetail, full func(dialog templ.Component) error) error {
	switch {
	case inDialog(r):
		_ = replaceDetail(datastar.NewSSE(w, r), view)
	case opensDetail(r):
		openDetailDialog(w, r, view)
	default:
		return full(detailDialog(view, true))
	}
	return nil
}

func openDetailDialog(w http.ResponseWriter, r *http.Request, view rowDetail) {
	stream := datastar.NewSSE(w, r)
	if stream.PatchElementTempl(pageTitle(page{title: view.title})) == nil {
		_ = stream.PatchElementTempl(detailOutlet(detailDialog(view, false)))
	}
}

func opensDetail(r *http.Request) bool {
	return datastarRequest(r) && r.Method == http.MethodGet && navigation(r) == ""
}

// replaceDetail puts another view in the open detail dialog.
func replaceDetail(stream *datastar.ServerSentEventGenerator, view rowDetail) error {
	if err := stream.PatchElementTempl(detailSwap(view), datastar.WithMode(datastar.ElementPatchModeReplace)); err != nil {
		return err
	}
	return stream.PatchElementTempl(pageTitle(page{title: view.title}))
}

// appendRows answers a Datastar request for the next page of a list: the rows
// go to the end of the list, and more replaces the link to the page after.
func appendRows(w http.ResponseWriter, r *http.Request, list string, rows, more templ.Component) {
	stream := datastar.NewSSE(w, r)
	if stream.PatchElementTempl(rows, datastar.WithSelector(list), datastar.WithMode(datastar.ElementPatchModeAppend)) == nil {
		_ = stream.PatchElementTempl(more)
	}
}
