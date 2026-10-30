// Package adminpage serves the owner-facing HTML admin pages.
//
// The pages are rendered from embedded html/template sources into a buffer
// first and only then written, so a template failure never emits a partial
// page. Every response carries a strict security header set, and the pages
// contain no JavaScript.
package adminpage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/admin"
	"github.com/su3h7am/olist-mcp/internal/owner"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
	"github.com/su3h7am/olist-mcp/internal/syncstate"
	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

const (
	loginPath      = "/admin/login"
	logoutPath     = "/admin/logout"
	connectPath    = "/admin/connect"
	dashboardPath  = "/admin"
	dashboardSlash = "/admin/"

	// contentSecurityPolicy forbids scripts and any external resource. Inline
	// styles are allowed because the pages ship their own small stylesheet. A
	// form may post only to this origin; formActionPolicy widens that for the
	// one page that redirects elsewhere.
	contentSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"

	// Fixed, non-identifying messages. No error text ever reaches the page.
	loginFailedMsg    = "Sign-in failed. Check the password and try again."
	accountsFailedMsg = "Account data is temporarily unavailable. Try again later."
	renderFailedMsg   = "The page could not be displayed."
	methodFailedMsg   = "method not allowed"
	notFoundMsg       = "not found"
)

// Coverage is one resource's mirror state for the dashboard. Resource names
// one of products, customers or orders; the embedded replicaread.Coverage
// carries the sync state read from the replica's sync_progress table.
type Coverage struct {
	Resource string
	replicaread.Coverage
}

// Account is one configured Olist account and its mirror coverage.
type Account struct {
	ID          string
	DisplayName string
	Coverage    []Coverage // may be empty
	// Connected reports whether Olist credentials are stored for the account. It
	// says nothing about whether they still work: a revoked token reads as
	// connected until a sync finds out.
	Connected bool
	// Activity is the live sync picture for the account, filled in from
	// syncstate.Registry.Snapshot. The zero value means nothing has been
	// observed yet and renders as "no activity yet".
	Activity syncstate.Account
}

// Config holds the owner UI dependencies. All fields are required.
type Config struct {
	// Owner authenticates the single administrator and provides login/logout.
	Owner *owner.Manager
	// Connect starts the Olist authorization flow for one account.
	Connect *admin.Handler
	// Accounts returns the configured accounts and their current coverage.
	Accounts func(context.Context) ([]Account, error)
	// ConnectOrigin is the origin the Connect button redirects to, that is the
	// Olist login page. Browsers apply form-action to the redirect that follows
	// a form POST, so without it the button silently does nothing. Optional;
	// an invalid value is ignored and the page keeps form-action 'self'.
	ConnectOrigin string
	// Now reports the current time for running durations and next-run text.
	// Optional; nil means time.Now. Tests set it for determinism.
	Now func() time.Time
}

// Handler serves the admin pages. Mount it at /admin/.
type Handler struct {
	owner    *owner.Manager
	connect  *admin.Handler
	accounts func(context.Context) ([]Account, error)
	pages    *template.Template
	// dashboardPolicy is the CSP of the dashboard, the only page whose form
	// redirects to another origin.
	dashboardPolicy string
	// now reports the current time; never nil.
	now func() time.Time
}

// New validates cfg and returns a handler.
func New(cfg Config) (*Handler, error) {
	if cfg.Owner == nil {
		return nil, errors.New("owner manager is required")
	}
	if cfg.Connect == nil {
		return nil, errors.New("connect handler is required")
	}
	if cfg.Accounts == nil {
		return nil, errors.New("accounts source is required")
	}
	pages, err := template.New("adminpage").Parse(pageTemplates)
	if err != nil {
		return nil, errors.New("cannot parse admin page templates")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Handler{owner: cfg.Owner, connect: cfg.Connect, accounts: cfg.Accounts, pages: pages,
		dashboardPolicy: formActionPolicy(cfg.ConnectOrigin), now: now}, nil
}

// ServeHTTP routes the admin paths. Only GET and POST are accepted.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	switch r.URL.Path {
	case loginPath:
		if !methodAllowed(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		if r.Method == http.MethodPost {
			h.owner.Login(w, r)
			return
		}
		h.loginPage(w, r)
	case logoutPath:
		if !methodAllowed(w, r, http.MethodPost) {
			return
		}
		h.owner.Logout(w, r)
	case connectPath:
		if !methodAllowed(w, r, http.MethodPost) {
			return
		}
		h.connect.Start(w, r)
	case dashboardPath, dashboardSlash:
		if !methodAllowed(w, r, http.MethodGet) {
			return
		}
		h.dashboard(w, r)
	default:
		http.Error(w, notFoundMsg, http.StatusNotFound)
	}
}

// methodAllowed answers 405 with an Allow header when the method is not one of
// allowed. It reports whether the caller should continue.
func methodAllowed(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for _, m := range allowed {
		if r.Method == m {
			return true
		}
	}
	w.Header().Set("Allow", joinMethods(allowed))
	http.Error(w, methodFailedMsg, http.StatusMethodNotAllowed)
	return false
}

func joinMethods(methods []string) string {
	out := ""
	for i, m := range methods {
		if i > 0 {
			out += ", "
		}
		out += m
	}
	return out
}

// setSecurityHeaders applies the fixed header set to every response.
func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Frame-Options", "DENY")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", contentSecurityPolicy)
}

// formActionPolicy returns the page policy with form-action widened to the given
// origins. Browsers check form-action against the redirect that follows a POST
// as well as against the POST itself, so a form that answers with a redirect to
// another origin needs that origin named. Anything that is not a bare http(s)
// origin is dropped, so a malformed value can only narrow the policy.
func formActionPolicy(origins ...string) string {
	allowed := "'self'"
	for _, raw := range origins {
		if origin, ok := bareOrigin(raw); ok {
			allowed += " " + origin
		}
	}
	return strings.Replace(contentSecurityPolicy, "form-action 'self'", "form-action "+allowed, 1)
}

// bareOrigin returns scheme://host[:port] for an http or https URL and reports
// false for anything else. The path, query and userinfo are discarded: a CSP
// source names an origin, and a path would silently narrow it.
func bareOrigin(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", false
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return "", false
	}
	// A CSP source list is space separated and ';' ends a directive, so a host
	// containing either would let a value inject directives.
	if strings.ContainsAny(u.Host, " ;,'\"\r\n\t") {
		return "", false
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), true
}

// loginPage renders the password form. The only dynamic input is whether a
// generic failure notice is shown; submitted values are never echoed.
func (h *Handler) loginPage(w http.ResponseWriter, r *http.Request) {
	data := loginData{}
	if r.URL.Query().Get("error") == "1" {
		data.Error = loginFailedMsg
	}
	h.render(w, "login", data)
}

// dashboard authenticates the owner, collects the accounts and renders the
// coverage table.
func (h *Handler) dashboard(w http.ResponseWriter, r *http.Request) {
	// The Connect form redirects to the Olist login page, which form-action must
	// name or the browser blocks the redirect and the button does nothing.
	w.Header().Set("Content-Security-Policy", h.dashboardPolicy)
	if _, err := h.owner.Owner(r); err != nil {
		http.Redirect(w, r, loginPath, http.StatusSeeOther)
		return
	}
	token, err := h.owner.CSRFToken(r)
	if err != nil {
		http.Redirect(w, r, loginPath, http.StatusSeeOther)
		return
	}
	now := h.now()
	data := dashboardData{CSRF: token, Updated: timestamp.Format(now)}
	accounts, err := h.accounts(r.Context())
	if err != nil {
		data.Error = accountsFailedMsg
	} else {
		data.Rows = rows(accounts, now)
		data.Summaries = summaries(accounts, now)
	}
	h.render(w, "dashboard", data)
}

// render executes the named template into a buffer and writes it only when the
// execution succeeded. On failure the response is a fixed 500 message.
func (h *Handler) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := h.pages.ExecuteTemplate(&buf, name, data); err != nil {
		http.Error(w, renderFailedMsg, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return
	}
}

type loginData struct {
	Error string
}

type dashboardData struct {
	CSRF      string
	Error     string
	Rows      []rowView
	Summaries []accountView
	Updated   string
}

// rowView is one table row. The first row of an account carries the account
// identity and the connect form; the remaining rows carry the coverage.
type rowView struct {
	First       bool
	ID          string
	DisplayName string
	NoCoverage  bool
	Connected   bool
	Resource    string
	Status      string
	LastSuccess string
	// Live fields from Activity.Resources, matched by resource name. Phase is
	// "no activity yet" when no entry matches, so a zero Activity never shows
	// a bare "error" or an empty cell that looks broken.
	Phase        string
	Progress     string
	RunningFor   string
	LastDuration string
	LastError    string
}

// accountView is the per-account summary block above the table.
type accountView struct {
	ID          string
	DisplayName string
	NoActivity  bool
	Cycle       string
	NextRun     string
	Throttled   string
	Demand      string
	DemandError string
	Cache       string
	CacheWarn   bool
}

// rows flattens accounts and their coverage into table rows, joining each row
// to its live Activity.Resources entry by resource name.
func rows(accounts []Account, now time.Time) []rowView {
	var out []rowView
	for _, a := range accounts {
		if len(a.Coverage) == 0 {
			live := liveFor(a.Activity, "", now)
			out = append(out, rowView{First: true, ID: a.ID, DisplayName: a.DisplayName, NoCoverage: true, Connected: a.Connected, Phase: live.Phase, Progress: live.Progress, RunningFor: live.RunningFor, LastDuration: live.LastDuration, LastError: live.LastError})
			continue
		}
		for i, c := range a.Coverage {
			live := liveFor(a.Activity, c.Resource, now)
			row := rowView{
				First:        i == 0,
				ID:           a.ID,
				DisplayName:  a.DisplayName,
				Connected:    a.Connected,
				Resource:     c.Resource,
				Status:       coverageStatus(c.Status),
				LastSuccess:  lastSuccessText(c.LastSuccessAt),
				Phase:        live.Phase,
				Progress:     live.Progress,
				RunningFor:   live.RunningFor,
				LastDuration: live.LastDuration,
				LastError:    live.LastError,
			}
			out = append(out, row)
		}
	}
	return out
}

// liveFor resolves the live columns for one resource row.
func liveFor(act syncstate.Account, resource string, now time.Time) rowView {
	for _, r := range act.Resources {
		if r.Name != resource {
			continue
		}
		v := rowView{Phase: string(r.Phase), Progress: progressText(r), LastError: r.LastError}
		if v.Phase == "" {
			v.Phase = string(syncstate.PhaseIdle)
		}
		if r.Phase == syncstate.PhaseRunning && !r.StartedAt.IsZero() {
			v.RunningFor = now.Sub(r.StartedAt).Round(time.Second).String()
		}
		if r.LastDuration > 0 {
			v.LastDuration = r.LastDuration.String()
		}
		return v
	}
	return rowView{Phase: "no activity yet"}
}

// progressText describes one pass, e.g. a full backfill with a known total or
// a delta pass bounded by a timestamp. The percentage is omitted when Total
// is 0 (unknown size) so the page never shows a bogus 0%.
func progressText(r syncstate.Resource) string {
	kind := string(r.Kind)
	if kind == "" {
		kind = string(syncstate.KindFull)
	}
	p := r.Progress
	var s string
	if p.Total > 0 {
		pct := p.Records * 100 / p.Total
		s = fmt.Sprintf("%s pass: %d / %d records (%d%%), %d skipped, %d pages", kind, p.Records, p.Total, pct, p.Skipped, p.Pages)
	} else {
		s = fmt.Sprintf("%s pass: %d records, %d skipped, %d pages", kind, p.Records, p.Skipped, p.Pages)
	}
	if r.Kind == syncstate.KindDelta && !r.Since.IsZero() {
		s += " changes since " + timestamp.Format(r.Since)
	}
	return s
}

// summaries builds one summary block per account.
func summaries(accounts []Account, now time.Time) []accountView {
	out := make([]accountView, 0, len(accounts))
	for _, a := range accounts {
		act := a.Activity
		v := accountView{ID: a.ID, DisplayName: a.DisplayName}
		if len(act.Resources) == 0 && act.Cycle == 0 && act.NextRun.IsZero() && act.Throttled.IsZero() &&
			act.Demand == (syncstate.Demand{}) && act.Cache == (syncstate.Cache{}) {
			v.NoActivity = true
		}
		v.Cycle = fmt.Sprintf("cycle %d", act.Cycle)
		v.NextRun = nextRunText(act, now)
		v.Throttled = throttleText(act, now)
		v.Demand, v.DemandError = demandText(act)
		v.Cache, v.CacheWarn = cacheText(act)
		out = append(out, v)
	}
	return out
}

// nextRunText says when the next cycle starts, or that one is running now.
func nextRunText(act syncstate.Account, now time.Time) string {
	for _, r := range act.Resources {
		if r.Phase == syncstate.PhaseRunning {
			return "running now"
		}
	}
	if act.NextRun.IsZero() {
		return "no next run scheduled"
	}
	if d := act.NextRun.Sub(now); d > 0 {
		return fmt.Sprintf("next run in %d minutes", int(d.Minutes()))
	}
	return "next run due"
}

// throttleText reports a recent 429 backoff; older ones are history.
func throttleText(act syncstate.Account, now time.Time) string {
	if !act.Throttled.IsZero() && now.Sub(act.Throttled) < 5*time.Minute {
		return fmt.Sprintf("rate limited, waited %s", act.Waiting.String())
	}
	return "not throttled"
}

// demandText counts agent-facing reads since the daemon started.
func demandText(act syncstate.Account) (string, string) {
	d := act.Demand
	last := "never"
	if !d.LastAt.IsZero() {
		last = timestamp.Format(d.LastAt)
	}
	s := fmt.Sprintf("Agents: %d mirror hits, %d live fetches, %d live searches, %d errors, %d rate-limited; last at %s",
		d.MirrorHits, d.LiveFetches, d.LiveSearches, d.Errors, d.RateLimited, last)
	return s, d.LastError
}

// cacheText describes the write-behind queue; drops always warn.
func cacheText(act syncstate.Account) (string, bool) {
	c := act.Cache
	s := fmt.Sprintf("Cache: %d queued, %d saved, %d dropped", c.Queued, c.Written, c.Dropped)
	return s, c.Dropped > 0
}

// coverageStatus maps a replica sync state to the dashboard status word. The
// replica reports done for a fully synced endpoint and running or paused for
// one still in progress; the dashboard keeps the older mirror words complete
// and partial for those. Pending and error pass through unchanged.
func coverageStatus(status string) string {
	switch status {
	case "done":
		return "complete"
	case "running", "paused":
		return "partial"
	case "":
		return "pending"
	default:
		return status
	}
}

// lastSuccessText formats the last successful run, or "never" when there is
// none. Replica timestamps are RFC 3339 text; a value that parses is
// normalized to UTC RFC 3339, anything else is shown verbatim.
func lastSuccessText(value string) string {
	if value == "" {
		return "never"
	}
	if parsed, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return timestamp.Format(parsed)
	}
	return value
}

const pageTemplates = `
{{define "login"}}<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Olist admin sign in</title>
<style>
body { font-family: system-ui, sans-serif; margin: 0; background: #1c1917; color: #e7e5e4; color-scheme: dark; }
main { max-width: 24rem; margin: 4rem auto; padding: 1.5rem; background: #292524; border: 1px solid #44403c; border-radius: .5rem; }
h1 { font-size: 1.25rem; margin: 0 0 1rem; }
label { display: block; font-size: .875rem; margin-bottom: .25rem; }
input[type=password] { width: 100%; box-sizing: border-box; padding: .5rem; border: 1px solid #57534e; border-radius: .25rem; background: #1c1917; color: #e7e5e4; }
button { margin-top: 1rem; padding: .5rem .75rem; border: 1px solid #57534e; border-radius: .25rem; background: #44403c; color: #f5f5f4; cursor: pointer; }
.error { padding: .5rem; margin: 0 0 1rem; background: #450a0a; border: 1px solid #991b1b; border-radius: .25rem; color: #fecaca; font-size: .875rem; }
</style>
</head>
<body>
<main>
<h1>Olist admin</h1>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{end}}
<form method="post" action="/admin/login">
<label for="password">Password</label>
<input id="password" name="password" type="password" autocomplete="current-password" required>
<button type="submit">Sign in</button>
</form>
</main>
</body>
</html>{{end}}

{{define "dashboard"}}<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="10">
<title>Olist admin</title>
<style>
body { font-family: system-ui, sans-serif; margin: 0; background: #1c1917; color: #e7e5e4; color-scheme: dark; }
main { max-width: 64rem; margin: 2rem auto; padding: 1.5rem; background: #292524; border: 1px solid #44403c; border-radius: .5rem; }
header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 1rem; }
h1 { font-size: 1.25rem; margin: 0; }
table { width: 100%; border-collapse: collapse; font-size: .875rem; }
th, td { text-align: left; padding: .4rem .5rem; border-bottom: 1px solid #44403c; vertical-align: top; }
th { background: #1c1917; font-weight: 600; }
button { padding: .3rem .6rem; border: 1px solid #57534e; border-radius: .25rem; background: #44403c; color: #f5f5f4; cursor: pointer; }
.error { padding: .5rem; margin: 0 0 1rem; background: #450a0a; border: 1px solid #991b1b; border-radius: .25rem; color: #fecaca; font-size: .875rem; }
.muted { color: #a8a29e; }
.warn { padding: .5rem; margin: .5rem 0; background: #422006; border: 1px solid #b45309; color: #fde68a; border-radius: .25rem; font-size: .875rem; }
.summary { border: 1px solid #44403c; border-radius: .25rem; padding: .5rem .75rem; margin: 0 0 1rem; font-size: .875rem; }
.summary h2 { font-size: 1rem; margin: 0 0 .25rem; }
.summary p { margin: .15rem 0; }
</style>
</head>
<body>
<main>
<header>
<h1>Olist mirror accounts</h1>
<form method="post" action="/admin/logout">
<input type="hidden" name="csrf_token" value="{{.CSRF}}">
<button type="submit">Sign out</button>
</form>
</header>
<p class="muted">updated {{.Updated}}</p>
{{if .Error}}<p class="error" role="alert">{{.Error}}</p>{{else}}
{{if .Summaries}}{{range .Summaries}}<section class="summary">
<h2>{{.ID}}</h2>
{{if .NoActivity}}<p class="muted">no activity yet</p>{{end}}
<p>{{.Cycle}}, {{.NextRun}}</p>
<p>{{.Throttled}}</p>
<p>{{.Demand}}{{if .DemandError}}: last error {{.DemandError}}{{end}}</p>
{{if .CacheWarn}}<p class="warn" role="alert">{{.Cache}} (warning: cache drops)</p>{{else}}<p>{{.Cache}}</p>{{end}}
</section>
{{end}}{{end}}
{{if .Rows}}
<table>
<thead>
<tr><th scope="col">Account</th><th scope="col">Name</th><th scope="col">Resource</th><th scope="col">Status</th><th scope="col">Last success</th><th scope="col">Phase</th><th scope="col">Progress</th><th scope="col">Running</th><th scope="col">Last pass</th><th scope="col">Last error</th><th scope="col">Olist connection</th></tr>
</thead>
{{range .Rows}}<tr>
{{if .First}}<td>{{.ID}}</td><td>{{.DisplayName}}</td>{{else}}<td></td><td></td>{{end}}
{{if .NoCoverage}}<td colspan="8" class="muted">No coverage recorded yet. {{.Phase}}</td>{{else}}<td>{{.Resource}}</td><td>{{.Status}}</td><td>{{.LastSuccess}}</td><td>{{.Phase}}</td><td>{{.Progress}}</td><td>{{.RunningFor}}</td><td>{{.LastDuration}}</td><td>{{.LastError}}</td>{{end}}
{{if .First}}<td><p>{{if .Connected}}Connected{{else}}Not connected{{end}}</p><form method="post" action="/admin/connect"><input type="hidden" name="account" value="{{.ID}}"><input type="hidden" name="csrf_token" value="{{$.CSRF}}"><button type="submit">{{if .Connected}}Reconnect{{else}}Connect{{end}}</button></form></td>{{else}}<td></td>{{end}}
</tr>
{{end}}
</table>
{{else}}<p class="muted">No accounts configured.</p>
{{end}}
{{end}}
</main>
</body>
</html>{{end}}
`
