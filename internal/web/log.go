package web

import (
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/a-h/templ"
	"github.com/starfederation/datastar-go/datastar"
)

func readSourceText(source string) string {
	switch source {
	case proxy.SourceReplica:
		return "Replica"
	case proxy.SourceReadThrough:
		return "Read-through"
	case proxy.SourceLive:
		return "Live request"
	case proxy.SourceMixed:
		return "Mixed"
	default:
		return "Unknown"
	}
}

// period is a choice of how far back the log and usage pages look.
type period struct {
	key, label string
	length     time.Duration
}

var periods = []period{
	{"1h", "Last hour", time.Hour},
	{"24h", "Last 24 hours", 24 * time.Hour},
	{"7d", "Last 7 days", 7 * 24 * time.Hour},
	{"30d", "Last 30 days", 30 * 24 * time.Hour},
}

// periodCustom is the period with a start and an end that the operator types.
// An empty period is everything that the log keeps.
const periodCustom = "custom"

// customTime preserves the date format of existing access-log links.
const customTime = "2006-01-02T15:04"

func findPeriod(key string) (period, bool) {
	at := slices.IndexFunc(periods, func(p period) bool { return p.key == key })
	if at < 0 {
		return period{}, false
	}
	return periods[at], true
}

// statusChoice is a choice of the status filter.
type statusChoice struct {
	key, label string
	min, max   int
}

var statusChoices = []statusChoice{
	{"ok", "Successful (2xx, 3xx)", 200, 399},
	{"errors", "Errors (4xx, 5xx)", 400, 599},
	{"401", "Unauthorized (401)", 401, 401},
	{"403", "Not allowed (403)", 403, 403},
	{"404", "Not found (404)", 404, 404},
	{"429", "Rate limited (429)", 429, 429},
	{"4xx", "Client errors (4xx)", 400, 499},
	{"5xx", "Server errors (5xx)", 500, 599},
}

// anonymous selects the requests without a valid credential.
const anonymous = "none"

// logQuery is the filter of the access log page, as its address holds it.
type logQuery struct {
	credential, account, operation, status, period, from, to string
	live                                                     bool
	// older is the ID of the row that the page continues after.
	older int64
}

// parseLogQuery reads the address of the log page. An unknown choice does not
// filter.
func parseLogQuery(values url.Values) logQuery {
	q := logQuery{
		credential: values.Get("credential"), account: values.Get("account"), operation: values.Get("operation"),
		live: values.Get("live") == "1",
	}
	if status := values.Get("status"); slices.ContainsFunc(statusChoices, func(c statusChoice) bool { return c.key == status }) {
		q.status = status
	}
	if key := values.Get("period"); key == periodCustom {
		q.period, q.from, q.to = key, values.Get("from"), values.Get("to")
	} else if _, ok := findPeriod(key); ok {
		q.period = key
	}
	q.older = pageCursor(values)
	// A view of past requests only cannot show new ones.
	q.live = q.live && q.canFollow()
	if q.live {
		q.older = 0
	}
	return q
}

func (q logQuery) canFollow() bool { return q.to == "" }

// polls tells whether the list asks for new requests by itself: it shows the
// newest ones, and no stream sends them.
func (q logQuery) polls() bool { return q.canFollow() && !q.live && q.older == 0 }

// filtered tells whether any filter is set.
func (q logQuery) filtered() bool {
	return q.credential+q.account+q.operation+q.status+q.period != ""
}

// values is the filter as query values, without the page and the live view.
func (q logQuery) values() url.Values {
	values := url.Values{}
	for name, value := range map[string]string{
		"credential": q.credential, "account": q.account, "operation": q.operation,
		"status": q.status, "period": q.period, "from": q.from, "to": q.to,
	} {
		if value != "" {
			values.Set(name, value)
		}
	}
	return values
}

// address is path with the filter and the extra values, given as name and
// value pairs.
func (q logQuery) address(path string, extra ...string) string {
	values := q.values()
	for i := 0; i+1 < len(extra); i += 2 {
		values.Set(extra[i], extra[i+1])
	}
	return queryAddress(path, values)
}

// here is the address of path that shows the list as it is now: with the
// filter, the page and the live view.
func (q logQuery) here(path string) string {
	switch {
	case q.live:
		return q.address(path, "live", "1")
	case q.older != 0:
		return q.address(path, "before", strconv.FormatInt(q.older, 10))
	}
	return q.address(path)
}

// filter is the storage filter of the query at now. The error is a FormError
// of the custom period.
func (q logQuery) filter(now time.Time) (storage.AccessLogFilter, error) {
	filter := storage.AccessLogFilter{AccountSlug: q.account, OperationID: q.operation, OlderThanID: q.older}
	if q.credential == anonymous {
		filter.Anonymous = true
	} else {
		filter.CredentialID = q.credential
	}
	for _, choice := range statusChoices {
		if choice.key == q.status {
			filter.MinStatus, filter.MaxStatus = choice.min, choice.max
		}
	}
	if chosen, ok := findPeriod(q.period); ok {
		filter.Since = now.Add(-chosen.length)
	}
	for _, field := range []struct {
		name, value string
		target      *time.Time
	}{{"from", q.from, &filter.Since}, {"to", q.to, &filter.Until}} {
		if field.value == "" {
			continue
		}
		at, err := time.ParseInLocation(customTime, strings.Replace(field.value, " ", "T", 1), time.UTC)
		if err != nil {
			return filter, admin.FormError{Field: field.name, Message: "Enter a date and a time. Format: YYYY-MM-DD HH:MM."}
		}
		*field.target = at
	}
	if !filter.Until.IsZero() {
		// The end includes its whole minute.
		filter.Until = filter.Until.Add(time.Minute - time.Microsecond)
		if filter.Until.Before(filter.Since) {
			return filter, admin.FormError{Field: "to", Message: "The end is before the start."}
		}
	}
	return filter, nil
}

// logView is what the access log page shows.
type logView struct {
	query       logQuery
	credentials []storage.Credential
	accounts    []storage.AccountSummary
	entries     []storage.AccessLogEntry
	older       bool
	problem     admin.FormError
	// patched marks a view that replaces the one in the page.
	patched bool
}

// logPage answers a page load with the page. Datastar asks the same address for
// the next page of a list, or for the list after a change of its filters.
func (d dashboard) logPage(w http.ResponseWriter, r *http.Request, current session) {
	switch {
	case !datastarRequest(r) || navigation(r) != "":
		d.renderLog(w, r, current, "Access log", nil)
	case parseLogQuery(r.URL.Query()).older != 0:
		d.moreLog(w, r)
	default:
		d.filterLog(w, r)
	}
}

// filterLog replaces the list with the one of the filters of the address. A
// wrong period is part of the list, so it is not a failed request.
func (d dashboard) filterLog(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	view, _, ok := d.loadLogView(w, r, now)
	if !ok {
		return
	}
	view.patched = true
	_ = datastar.NewSSE(w, r).PatchElementTempl(logSection(d.base, view, now))
}

// loadLog reads the requests that the address asks for. status is not OK when
// the period is wrong, and then view.problem says why.
func (d dashboard) loadLog(w http.ResponseWriter, r *http.Request, now time.Time) (view logView, status int, ok bool) {
	view = logView{query: parseLogQuery(r.URL.Query())}
	filter, err := view.query.filter(now)
	if errors.As(err, &view.problem) {
		view.query.live = false
		return view, http.StatusBadRequest, true
	}
	if view.entries, view.older, err = d.activity.Requests(r.Context(), filter); err != nil {
		serverError(w, r, err)
		return view, 0, false
	}
	return view, http.StatusOK, true
}

// moreLog answers the link at the end of the list: the next page of requests.
func (d dashboard) moreLog(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	view, status, ok := d.loadLog(w, r, now)
	switch {
	case !ok:
	case status != http.StatusOK:
		http.Error(w, "Invalid page", http.StatusBadRequest)
	default:
		appendRows(w, r, "#log-rows", logRows(d.base, view.query, view.entries), logMore(d.base, view.query, view.entries, view.older))
	}
}

// renderLog writes the list of the log page, as the address asks for it, with
// the dialog of one request when dialog is set.
func (d dashboard) renderLog(w http.ResponseWriter, r *http.Request, current session, title string, dialog templ.Component) {
	now := time.Now()
	view, status, ok := d.loadLogView(w, r, now)
	if !ok {
		return
	}
	render(w, r, status, accessLogView(d.base, current.csrf, title, view, now, dialog))
}

// loadLogView is loadLog with the choices of the filters.
func (d dashboard) loadLogView(w http.ResponseWriter, r *http.Request, now time.Time) (view logView, status int, ok bool) {
	if view, status, ok = d.loadLog(w, r, now); !ok {
		return view, status, false
	}
	var err error
	if view.credentials, err = d.credentials.List(r.Context()); err != nil {
		serverError(w, r, err)
		return view, 0, false
	}
	if view.accounts, err = d.accounts.List(r.Context()); err != nil {
		serverError(w, r, err)
		return view, 0, false
	}
	return view, status, true
}

func (d dashboard) logEntryPage(w http.ResponseWriter, r *http.Request, current session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		d.notFound(w, r)
		return
	}
	entry, err := d.activity.Request(r.Context(), id)
	if errors.Is(err, storage.ErrNotFound) {
		d.notFound(w, r)
		return
	}
	if err != nil {
		serverError(w, r, err)
		return
	}
	list, err := d.accounts.List(r.Context())
	if err != nil {
		serverError(w, r, err)
		return
	}
	query := parseLogQuery(r.URL.Query())
	view := rowDetail{
		title: operationTitle(entry),
		url:   query.here(d.base + "/log/" + strconv.FormatInt(id, 10)),
		back:  query.here(d.base + "/log"),
		body:  requestDetail(d.base, entry, accountNames(list)),
	}
	d.showDetail(w, r, view, func(dialog templ.Component) {
		d.renderLog(w, r, current, view.title, dialog)
	})
}

const (
	liveInterval = time.Second
	// liveHeartbeat keeps a quiet stream open through proxies.
	liveHeartbeat = 15 * time.Second
	// liveWriteTimeout is the time that one message of a stream may take.
	liveWriteTimeout = 30 * time.Second
)

// logStream sends the newest matching requests, then again each time a new one
// is logged. It ends when the operator leaves, the session ends or the gateway
// stops. It does not count as activity of the session.
func (d dashboard) logStream(w http.ResponseWriter, r *http.Request, current session) {
	query, filter, ok := followable(w, r)
	if !ok {
		return
	}
	query.live = true
	live, err := d.activity.Follow(r.Context(), filter)
	if err != nil {
		serverError(w, r, err)
		return
	}
	// The write timeout of the server is for one answer; a stream moves its
	// deadline as long as it runs.
	deadline := http.NewResponseController(w)
	extend := func() { _ = deadline.SetWriteDeadline(time.Now().Add(liveWriteTimeout)) }
	extend()
	stream := datastar.NewSSE(w, r)
	send := func() error {
		return stream.PatchElementTempl(logResults(d.base, query, live.Window(), false))
	}
	if send() != nil {
		return
	}
	ticker := time.NewTicker(d.liveInterval)
	defer ticker.Stop()
	sent := time.Now()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-d.stopping:
			return
		case <-ticker.C:
		}
		extend()
		if err := d.users.Active(r.Context(), current.token); err != nil {
			if errors.Is(err, admin.ErrSession) {
				goTo(w, r, d.base+"/login")
			}
			return
		}
		changed, err := live.Poll(r.Context())
		switch {
		case err != nil:
			return
		case changed:
			err = send()
		case time.Since(sent) >= liveHeartbeat:
			err = stream.PatchSignals([]byte("{}"))
		default:
			continue
		}
		if err != nil {
			return
		}
		sent = time.Now()
	}
}

// logLive patches the newest matching requests.
func (d dashboard) logLive(w http.ResponseWriter, r *http.Request, _ session) {
	query, filter, ok := followable(w, r)
	if !ok {
		return
	}
	entries, older, err := d.activity.Requests(r.Context(), filter)
	if err != nil {
		serverError(w, r, err)
		return
	}
	patchLive(w, r, logResults(d.base, query, entries, older))
}

// followable reads the filter of a request for the newest requests, which a
// period that ended cannot have; else it answers the request.
func followable(w http.ResponseWriter, r *http.Request) (logQuery, storage.AccessLogFilter, bool) {
	query := parseLogQuery(r.URL.Query())
	query.live, query.older = false, 0
	filter, err := query.filter(time.Now())
	if err != nil || !query.canFollow() {
		http.Error(w, "Invalid filter", http.StatusBadRequest)
		return query, filter, false
	}
	return query, filter, true
}

func logOperationGroups() []admin.Resource {
	byTag := map[string][]catalog.Operation{}
	for _, op := range catalog.Operations() {
		byTag[op.Tag] = append(byTag[op.Tag], op)
	}
	groups := make([]admin.Resource, 0, len(byTag))
	for _, tag := range slices.Sorted(maps.Keys(byTag)) {
		groups = append(groups, admin.Resource{Name: tag, Operations: byTag[tag]})
	}
	return groups
}
