package web

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/Su3h7aM/olist-mcp/internal/web/components"
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

// The dashboard navigates in place (D0059): a navigation asks an address for the
// parts of its page that change, and Datastar patches them. Every page is
// one template, whose layout writes the document or only those parts.

// navHeader marks a request that wants a page in place. Its value is navPage
// for another page, or navRefresh for the page that the browser shows, which
// keeps the scroll position and the controls.
const (
	navHeader  = "X-Dashboard-Nav"
	navPage    = "page"
	navRefresh = "refresh"
)

// navigation returns how a request wants its page in place, or "" for a
// request that wants the document or that is not a navigation.
func navigation(r *http.Request) string {
	if r.Method != http.MethodGet || !datastarRequest(r) {
		return ""
	}
	switch mode := r.Header.Get(navHeader); mode {
	case navPage, navRefresh:
		return mode
	}
	return ""
}

// The behaviour of the page is Datastar expressions that this file renders on
// the body, so the dashboard needs no script of its own (D0060). The body keeps
// the history, the scroll position and the focus, and loads the address as a
// document when the server does not answer.

const discardDialogID = "discard-changes"
const dirtyForm = "querySelector('form[data-warn-unsaved][data-dirty]')"

const requestDiscard = `const confirmation = document.getElementById('` + discardDialogID + `');
	if (!confirmation.open) {
		confirmation.backTo = source;
		confirmation.proceed = () => { if (form.isConnected) { form.removeAttribute('data-dirty'); resume() } };
		confirmation.showModal();
	}`

const discardChanges = `const confirmation = el.closest('dialog');
	const proceed = confirmation.proceed;
	confirmation.backTo = null;
	confirmation.close();
	proceed?.()`

const keepChanges = `const source = el.backTo;
	el.backTo = el.proceed = null;
	if (source?.isConnected) source.focus({preventScroll: true})`

func leaveClick(base string) string {
	return linkDestination(base) + `const dialog = evt.target.closest?.('dialog');
		const close = evt.target.closest?.('[data-leaves]') || (evt.target === dialog ? dialog : null);
		if (!close && !url) return;
		const form = (close ? dialog : document)?.` + dirtyForm + `;
		if (!form) return;
		evt.preventDefault(); evt.stopImmediatePropagation();
		const target = close || link;
		const source = target === dialog ? document.activeElement : target;
		const resume = () => target.click(); ` + requestDiscard
}

const leaveOnEscape = `const dialog = evt.target;
	const form = dialog.` + dirtyForm + `;
	if (!form) return;
	evt.preventDefault();
	const source = document.activeElement;
	const resume = () => dialog.close(); ` + requestDiscard

// visit asks the server for the part of the page at the address in url, as the
// mode says. A newer visit ends the earlier one. A failed visit is not tried
// again: when nothing answers, the body loads the address as a document.
const visit = "document.body.nav?.abort(); document.body.nav = new AbortController(); " +
	"@get(url.pathname + url.search, {headers: {'" + navHeader + "': mode}, requestCancellation: document.body.nav, retry: 'never', openWhenHidden: true, filterSignals: {include: /^$/}})"

// showURL shows url in place. The page that the browser has is refreshed, and
// another one replaces it and gets a history entry. The entry that the browser
// leaves keeps its scroll position.
const showURL = "const mode = url.pathname === location.pathname ? '" + navRefresh + "' : '" + navPage + "'; " +
	"history.replaceState({y: scrollY}, ''); url.href === location.href || history.pushState(null, '', url); " +
	"$_here = location.href; " + visit

func inside(base string) string {
	return "url.origin === location.origin && url.pathname.startsWith(" + jsString(base+"/") + ")"
}

func linkDestination(base string) string {
	return `const link = evt.target.closest?.('a[href]');
		let url = null;
		if (link && !evt.defaultPrevented && evt.button === 0 && !evt.ctrlKey && !evt.metaKey && !evt.shiftKey && !evt.altKey && !link.target && !link.hasAttribute('download')) {
			url = new URL(link.href);
			if (!(` + inside(base) + `) || (url.hash && url.pathname === location.pathname && url.search === location.search)) url = null;
		}
		`
}

// A link that stays in the dashboard shows its page in place. Datastar and the
// links of a row handle their clicks first and prevent the default; modifier
// keys, other buttons, other windows and downloads stay with the browser.
func clickLink(base string) string {
	return "$_here = location.href; " + linkDestination(base) + "if (!url) return; evt.preventDefault(); " + showURL
}

// followGoto is the end of a Datastar form: the server names the next page in
// the goto signal. An ended session leads to the sign-in page, which brings the
// operator back to this page (login.go). The sign-in page and every other site
// are documents.
func followGoto(base string) string {
	signin := jsString(base + "/login")
	return "if (!$goto) return; const url = new URL($goto, location.href); $goto = ''; " +
		"if (url.pathname === " + signin + ") { location.assign(" + signin + " + '?next=' + encodeURIComponent(location.pathname + location.search)); return } " +
		"if (!(" + inside(base) + ")) { location.assign(url); return } " + showURL
}

// backOrForward shows the page of the history entry that the browser went to,
// or goes back to the page with the changed form when the operator stays.
const backOrForward = `const form = document.` + dirtyForm + `;
	if (form && location.href !== $_here) {
		history.pushState(null, '', $_here);
		const source = document.activeElement;
		const resume = () => history.back(); ` + requestDiscard + `
		return;
	}
	if (form) return;
	const url = new URL(location.href), mode = '` + navPage + `'; $_here = location.href; ` + visit

// answers follows each Datastar request. A request that ended without any
// answer failed: a navigation loads its address as a document, and another
// request opens the dialog that says so, except a poll of the page, which the
// next one repeats and which must not interrupt the operator. After a navigation, a focus that fell
// to the page or to a disabled control goes to the heading of what changed.
const answers = "const d = evt.detail, t = d.type; " +
	"if (t === 'started') { if (!d.el.sent) d.el.heard = false; d.el.sent = (d.el.sent || 0) + 1; return } " +
	"if (t.startsWith('datastar-')) { d.el.heard = true; if (t === 'datastar-patch-elements') " + components.RefreshTimes + "; return } " +
	"if (t !== 'finished' || --d.el.sent > 0 || !d.el.isConnected || d.el.hasAttribute('" + livePollMarker + "')) return; " +
	"if (d.el.heard) { d.el === document.body && requestAnimationFrame(() => { const at = document.activeElement; (at === document.body || at.matches(':disabled')) && (document.querySelector('#detail-dialog #detail-title') || document.querySelector('#page h1'))?.focus({preventScroll: true}) }); return } " +
	"if (d.el === document.body) { location.assign(location.href); return } " +
	"const problem = document.getElementById('problem'); problem && !problem.open && problem.showModal()"

// navigationAttributes make the body of a signed-in page navigate in place.
// The signals that start with an underscore stay in the browser.
func navigationAttributes(inPlace bool, base string) templ.Attributes {
	if !inPlace {
		return nil
	}
	return templ.Attributes{
		"data-signals":                 "{goto: '', _here: ''}",
		"data-init":                    "history.scrollRestoration = 'manual'; $_here = location.href",
		"data-effect":                  followGoto(base),
		"data-on:click":                clickLink(base),
		"data-on:input":                "$_here = location.href; evt.target.form?.matches('[data-warn-unsaved]') && evt.target.form.setAttribute('data-dirty', '')",
		"data-on:submit__capture":      "evt.target.removeAttribute('data-dirty')",
		"data-on:click__capture":       leaveClick(base),
		"data-on:cancel__capture":      leaveOnEscape,
		"data-on:beforeunload__window": "if (document." + dirtyForm + ") { evt.preventDefault(); evt.returnValue = ' ' }",
		"data-on:popstate__window":     backOrForward,
		"data-on:datastar-fetch":       answers,
	}
}

// arrived runs in a page that a navigation brought: it takes the address that
// the server answered, which a redirect may have changed, starts at the top
// (Back restores the position) and moves the focus to the heading.
func arrived(address string) string {
	a := jsString(address)
	return "location.pathname + location.search !== " + a + " && history.replaceState(history.state, '', " + a + "); $_here = location.href; " +
		"scrollTo(0, history.state?.y || 0); document.querySelector('#page h1')?.focus({preventScroll: true})"
}

// listTitle gives the title of the list back to the browser when the dialog of
// one of its rows closes. The main navigation names the list.
const listTitle = "const tab = document.querySelector('#main-nav [aria-current=page]'); tab && (document.title = tab.textContent.trim() + ' · ' + document.title.split(' · ').pop())"

// A pagePart is a part of a page that a navigation replaces.
type pagePart int

const (
	// partHead is the title and the main navigation.
	partHead pagePart = iota + 1
	// partContent is the region under the header.
	partContent
	// partDialog is the body of the detail dialog of a page, if it has one.
	partDialog
)

type fragment struct {
	part pagePart
	// arrival is the address of a page that the browser did not show: it
	// takes the address, starts at the top and moves the focus to the heading.
	arrival string
}

type fragmentKey struct{}

// fragmentOf returns the part of the page that is being rendered, if only a
// part is.
func fragmentOf(ctx context.Context) (fragment, bool) {
	part, ok := ctx.Value(fragmentKey{}).(fragment)
	return part, ok
}

func only(page templ.Component, part fragment) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		return page.Render(context.WithValue(ctx, fragmentKey{}, part), w)
	})
}

// renderInPlace patches the page into the document that the browser shows.
func renderInPlace(w http.ResponseWriter, r *http.Request, mode string, page templ.Component) {
	stream := datastar.NewSSE(w, r)
	if stream.PatchElementTempl(only(page, fragment{part: partHead})) != nil {
		return
	}
	if mode == navRefresh {
		// A morph keeps the elements that stay, such as an open dialog.
		if stream.PatchElementTempl(only(page, fragment{part: partContent})) != nil {
			return
		}
		// The body of that dialog starts anew, so that its controls and notices
		// show what is saved and not what the browser holds.
		var dialog strings.Builder
		if only(page, fragment{part: partDialog}).Render(stream.Context(), &dialog) == nil && dialog.Len() > 0 {
			_ = stream.PatchElements(dialog.String(), datastar.WithMode(datastar.ElementPatchModeReplace))
		}
		return
	}
	// A replacement starts the new page with fresh controls.
	_ = stream.PatchElementTempl(only(page, fragment{part: partContent, arrival: addressOf(r.Context())}),
		datastar.WithMode(datastar.ElementPatchModeReplace), datastar.WithViewTransitions())
}

type addressKey struct{}

// withAddress keeps the address of the request, with the base path of the
// dashboard, for a page that a navigation shows. It removes the signals that
// Datastar adds to the query of its GET requests: no page reads them, and they
// must not reach an address that the browser shows.
func withAddress(r *http.Request, base string) *http.Request {
	if r.Method == http.MethodGet && datastarRequest(r) {
		var kept []string
		for _, parameter := range strings.Split(r.URL.RawQuery, "&") {
			if parameter != "" && !strings.HasPrefix(parameter, datastar.DatastarKey+"=") {
				kept = append(kept, parameter)
			}
		}
		r.URL.RawQuery = strings.Join(kept, "&")
	}
	address := base + r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		address += "?" + r.URL.RawQuery
	}
	return r.WithContext(context.WithValue(r.Context(), addressKey{}, address))
}

func addressOf(ctx context.Context) string {
	address, _ := ctx.Value(addressKey{}).(string)
	return address
}
