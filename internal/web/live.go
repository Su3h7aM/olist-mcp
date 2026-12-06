package web

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

// A page keeps its data current by itself: it asks a live route from time to
// time, and the server patches the parts that hold data. Without scripts the
// page is as it was served.

const (
	// fastPoll is for data that moves while the operator watches it.
	fastPoll = 3 * time.Second
	// slowPoll is for lists that change now and then.
	slowPoll = 5 * time.Second
)

// livePollMarker marks the element that polls, so that a poll without an
// answer stays quiet (see answers).
const livePollMarker = "data-live-poll"

// passive is authenticated for a request that the page sends by itself. It is
// no activity of the operator, so it does not extend the session: an
// unattended page still signs out.
func (d dashboard) passive(next func(http.ResponseWriter, *http.Request, session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := d.readCookie(r, "session")
		err := d.users.Active(r.Context(), token)
		if errors.Is(err, admin.ErrSession) {
			d.signInFirst(w, r)
			return
		}
		if err != nil {
			serverError(w, r, err)
			return
		}
		d.datastarPolicy(w)
		next(w, r, session{token: token, csrf: admin.SessionCSRF(token)})
	}
}

// livePoll makes an element ask path every interval while it is in the page.
// A hidden tab asks nothing: openWhenHidden only ends a request that is on its
// way when the tab hides, so the expression checks too. Each of pauses is a
// condition under which the page does not ask.
func livePoll(path string, every time.Duration, pauses ...string) templ.Attributes {
	expression := "document.hidden || "
	for _, pause := range pauses {
		expression += pause + " || "
	}
	expression += "@get(" + jsString(path) + ", {openWhenHidden: false, retry: 'never', requestCancellation: 'cleanup'})"
	return templ.Attributes{
		"data-on-interval__duration." + strconv.Itoa(int(every/time.Second)) + "s": expression,
		livePollMarker: true,
	}
}

// readingOlder pauses the poll of a list that loads in pages: while the link to
// the next page is in view, and after older rows joined the list. A patch with
// the newest page would take those rows away from under the operator. rows and
// more are the IDs of the list and of its link; size is the length of a page.
func readingOlder(rows, more string, size int) string {
	return "document.getElementById('" + rows + "')?.children.length > " + strconv.Itoa(size) +
		" || document.querySelector('#" + more + " a')?.getBoundingClientRect().top < innerHeight"
}

// patchLive answers a poll: each component replaces the element with its ID.
func patchLive(w http.ResponseWriter, r *http.Request, components ...templ.Component) {
	stream := datastar.NewSSE(w, r)
	for _, component := range components {
		if stream.PatchElementTempl(component) != nil {
			return
		}
	}
}
