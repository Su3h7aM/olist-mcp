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
	"github.com/Su3h7aM/olist-mcp/internal/web/components"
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
func (d dashboard) logPage(w http.ResponseWriter, r *http.Request, current session) error {
	switch {
	case !opensDetail(r):
		return d.renderLog(w, r, current, "Access log", nil)
	case parseLogQuery(r.URL.Query()).older != 0:
		return d.moreLog(w, r)
	}
	// A wrong period is part of the list, so it is not a failed request.
	now := time.Now()
	view, _, err := d.loadLogView(r, now)
	if err != nil {
		return err
	}
	view.patched = true
	_ = datastar.NewSSE(w, r).PatchElementTempl(logSection(d.base, view, now))
	return nil
}

// loadLog reads the requests that the address asks for. status is not OK when
// the period is wrong, and then view.problem says why.
func (d dashboard) loadLog(r *http.Request, now time.Time) (view logView, status int, err error) {
	view = logView{query: parseLogQuery(r.URL.Query())}
	filter, err := view.query.filter(now)
	if errors.As(err, &view.problem) {
		view.query.live = false
		return view, http.StatusBadRequest, nil
	}
	if view.entries, view.older, err = d.activity.Requests(r.Context(), filter); err != nil {
		return view, 0, err
	}
	return view, http.StatusOK, nil
}

// moreLog answers the link at the end of the list: the next page of requests.
func (d dashboard) moreLog(w http.ResponseWriter, r *http.Request) error {
	view, status, err := d.loadLog(r, time.Now())
	switch {
	case err != nil:
		return err
	case status != http.StatusOK:
		return statusError{http.StatusBadRequest, "Invalid page"}
	}
	appendRows(w, r, "#log-rows", logRows(d.base, view.query, view.entries), logMore(d.base, view.query, view.entries, view.older))
	return nil
}

// renderLog writes the list of the log page, as the address asks for it, with
// the dialog of one request when open is set.
func (d dashboard) renderLog(w http.ResponseWriter, r *http.Request, current session, title string, open *Detail) error {
	now := time.Now()
	view, status, err := d.loadLogView(r, now)
	if err != nil {
		return err
	}
	return d.show(w, r, current, status, Page{Title: title, Section: sectionLog, Content: logSection(d.base, view, now), Detail: open})
}

// loadLogView is loadLog with the choices of the filters.
func (d dashboard) loadLogView(r *http.Request, now time.Time) (view logView, status int, err error) {
	if view, status, err = d.loadLog(r, now); err != nil {
		return view, 0, err
	}
	if view.credentials, err = d.credentials.List(r.Context()); err != nil {
		return view, 0, err
	}
	view.accounts, err = d.accounts.List(r.Context())
	return view, status, err
}

func (d dashboard) logEntryPage(w http.ResponseWriter, r *http.Request, current session) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return errNoPage
	}
	entry, err := d.activity.AccessLog(r.Context(), id)
	if err != nil {
		return routeMiss(err)
	}
	list, err := d.accounts.List(r.Context())
	if err != nil {
		return err
	}
	query := parseLogQuery(r.URL.Query())
	view := Detail{
		Title:   operationTitle(entry),
		Address: query.here(d.base + "/log/" + strconv.FormatInt(id, 10)),
		Back:    query.here(d.base + "/log"),
		Body:    requestDetail(d.base, entry, accountNames(list)),
	}
	if sendDetail(w, r, view) {
		return nil
	}
	return d.renderLog(w, r, current, view.Title, &view)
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
func (d dashboard) logStream(w http.ResponseWriter, r *http.Request, current session) error {
	query, filter, err := followable(r)
	if err != nil {
		return err
	}
	query.live = true
	live, err := d.activity.Follow(r.Context(), filter)
	if err != nil {
		return err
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
		return nil
	}
	ticker := time.NewTicker(d.liveInterval)
	defer ticker.Stop()
	sent := time.Now()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-d.stopping:
			return nil
		case <-ticker.C:
		}
		extend()
		if err := d.users.Active(r.Context(), current.token); err != nil {
			if errors.Is(err, admin.ErrSession) {
				goTo(w, r, d.base+"/login")
			}
			return nil
		}
		changed, err := live.Poll(r.Context())
		switch {
		case err != nil:
			return nil
		case changed:
			err = send()
		case time.Since(sent) >= liveHeartbeat:
			err = stream.PatchSignals([]byte("{}"))
		default:
			continue
		}
		if err != nil {
			return nil
		}
		sent = time.Now()
	}
}

// logLive is the poll of the newest matching requests.
func (d dashboard) logLive(r *http.Request, _ session) ([]templ.Component, error) {
	query, filter, err := followable(r)
	if err != nil {
		return nil, err
	}
	entries, older, err := d.activity.Requests(r.Context(), filter)
	return []templ.Component{logResults(d.base, query, entries, older)}, err
}

// followable reads the filter of a request for the newest requests, which a
// period that ended cannot have.
func followable(r *http.Request) (logQuery, storage.AccessLogFilter, error) {
	query := parseLogQuery(r.URL.Query())
	query.live, query.older = false, 0
	filter, err := query.filter(time.Now())
	if err != nil || !query.canFollow() {
		return query, filter, statusError{http.StatusBadRequest, "Invalid filter"}
	}
	return query, filter, nil
}

func logMore(base string, query logQuery, entries []storage.AccessLogEntry, older bool) templ.Component {
	href := ""
	if older {
		href = query.address(base+"/log", "before", strconv.FormatInt(entries[len(entries)-1].ID, 10))
	}
	return moreRows("log-more", "Older requests", href)
}

// logLiveButton starts or stops the live view; a view that cannot follow has
// none.
func logLiveButton(path string, view logView) templ.Component {
	switch query := view.query; {
	case query.live:
		return components.LinkButton(components.LinkButtonArgs{Href: templ.SafeURL(query.address(path)), Variant: "outline", Class: components.Action, Icon: "stop", Label: "Stop live view"})
	case query.canFollow() && view.problem.Field == "":
		return components.LinkButton(components.LinkButtonArgs{Href: templ.SafeURL(query.address(path, "live", "1")), Class: components.Action, Icon: "play", Label: "Start live view"})
	}
	return nil
}

func httpStatus(status int) templ.Component {
	return components.Badge(statusClass(status), strconv.Itoa(status))
}

// queryParameters writes a logged query string one parameter a line; a query
// that cannot be read shows as it is.
func queryParameters(raw string) []string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return []string{raw}
	}
	var texts []string
	for _, name := range slices.Sorted(maps.Keys(values)) {
		for _, value := range values[name] {
			texts = append(texts, name+"="+value)
		}
	}
	return texts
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
