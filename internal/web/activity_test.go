package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// activityStore is a fake of the monitoring queries. It records the log
// filters and returns the entries that were logged.
type activityStore struct {
	accounts    []storage.AccountSummary
	mu          sync.Mutex
	entries     []storage.AccessLogEntry // oldest first
	filters     []storage.AccessLogFilter
	usage       admin.Usage
	since       time.Time
	audit       []storage.AuditEntry // newest first
	auditFilter storage.AuditFilter
}

func (s *activityStore) add(entries ...storage.AccessLogEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = append(s.entries, entries...)
}

func (s *activityStore) ListAccessLogs(_ context.Context, filter storage.AccessLogFilter) ([]storage.AccessLogEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.filters = append(s.filters, filter)
	var result []storage.AccessLogEntry
	for _, entry := range slices.Backward(s.entries) {
		if entry.ID > filter.AfterID && (filter.OlderThanID == 0 || entry.ID < filter.OlderThanID) && (filter.UpToID == 0 || entry.ID <= filter.UpToID) && len(result) < filter.Limit {
			result = append(result, entry)
		}
	}
	return result, nil
}

func (s *activityStore) AccessLog(_ context.Context, id int64) (storage.AccessLogEntry, error) {
	for _, entry := range s.entries {
		if entry.ID == id {
			return entry, nil
		}
	}
	return storage.AccessLogEntry{}, storage.ErrNotFound
}

func (s *activityStore) OlistDenials(context.Context, string) (map[string]time.Time, error) {
	return nil, nil
}

func (s *activityStore) LatestAccessLogID(context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.entries) == 0 {
		return 0, nil
	}
	return s.entries[len(s.entries)-1].ID, nil
}

func (s *activityStore) UsageByCredential(_ context.Context, since time.Time) ([]storage.Usage, error) {
	s.since = since
	return s.usage.Credentials, nil
}

func (s *activityStore) UsageByAccount(context.Context, time.Time) ([]storage.Usage, error) {
	return s.usage.Accounts, nil
}

func (s *activityStore) AccountSummaries(context.Context) ([]storage.AccountSummary, error) {
	return s.accounts, nil
}

func (s *activityStore) ListAudit(_ context.Context, filter storage.AuditFilter) ([]storage.AuditEntry, error) {
	s.auditFilter = filter
	if !utf8.ValidString(filter.Kind) || strings.ContainsRune(filter.Kind, 0) ||
		!utf8.ValidString(filter.Actor) || strings.ContainsRune(filter.Actor, 0) {
		return nil, nil
	}
	var result []storage.AuditEntry
	for _, entry := range s.audit {
		if len(result) == filter.Limit {
			break
		}
		if (filter.OlderThanID <= 0 || entry.ID < filter.OlderThanID) &&
			(filter.Kind == "" || strings.HasPrefix(entry.Action, filter.Kind+".")) &&
			strings.Contains(strings.ToLower(entry.Actor), strings.ToLower(filter.Actor)) {
			result = append(result, entry)
		}
	}
	return result, nil
}

func logEntry(id int64, path string, status int) storage.AccessLogEntry {
	credential := "partner"
	return storage.AccessLogEntry{
		ID: id, OccurredAt: time.Date(2026, 11, 20, 10, 0, int(id), 0, time.UTC), RequestID: "request-" + path,
		CredentialID: &credential, CredentialName: "Collection partner", TokenPrefix: "olgw_partner1",
		ClientIP: "192.0.2.9", AccountSlug: "north", OperationID: listReceivables, Method: "GET", Path: path,
		QueryString: "limit=5&nomeCliente=Maria+Teste", FixedFilters: map[string][]string{"situacao": {"atrasadas"}},
		Status: status, Attempts: 1, DurationMs: 1250, ResponseBytes: 512,
	}
}

type activityFixture struct {
	credentialsFixture
	activity *activityStore
	users    *loginStore
	stopping chan struct{}
}

func newActivityFixture(t *testing.T) activityFixture {
	t.Helper()
	base, users := testUsers(t)
	accountStore := &securityAccountStore{loginStore: base, list: []storage.AccountSummary{summary("north", "North Store", accounts.StatusActive)}}
	credentials := &credentialStore{list: []storage.Credential{{ID: "partner", Name: "Collection partner", TokenPrefix: "olgw_partner1", Status: storage.CredentialStatusActive}}}
	store := &activityStore{accounts: accountStore.list}
	budgets, err := ratelimit.NewRegistry(ratelimit.Config{DefaultPercent: 50, Burst: 4, MaxConcurrent: 4, MaxBlock: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	for _, lane := range []ratelimit.Lane{ratelimit.LaneLive, ratelimit.LaneWrite, ratelimit.LaneReadThrough, ratelimit.LaneSync} {
		release, _, err := budgets.For(accountStore.list[0].ID).Acquire(t.Context(), lane)
		if err != nil {
			t.Fatal(err)
		}
		release()
	}
	stopping := make(chan struct{})
	handler := New(Options{
		Base: "/operator", Secure: true, Users: users, Accounts: admin.NewAccounts(accountStore, nil),
		Credentials: admin.NewCredentials(credentials), Activity: admin.NewActivity(store, budgets),
		Stopping: stopping, LiveInterval: time.Millisecond,
	})
	session, csrf := signInSession(t, handler, "/operator")
	return activityFixture{credentialsFixture{t, handler, credentials, session, csrf}, store, base, stopping}
}

func TestAccessLogPageFilters(t *testing.T) {
	f := newActivityFixture(t)
	body := f.get("/log", http.StatusOK)
	mustContain(t, "empty log", body, "No requests yet.", "Start live view", `href="/operator/log?live=1"`, `<optgroup label="Contas a receber">`)
	mustNotContain(t, "empty log", body, "log/stream", "log-address")
	// The reset control is disabled at the defaults, and the only submit button
	// is for a browser without scripts.
	disabled := regexp.MustCompile(`<button type="button" class="[^"]*" disabled><svg aria-hidden="true"[^>]*>[^<]*(?:<path[^>]*></path>\s*)*</svg>\s*Clear filters`)
	if !disabled.MatchString(body) {
		t.Error("Clear filters is not disabled at the default filters")
	}
	if got := strings.Count(body, "Apply filters"); got != 1 || !regexp.MustCompile(`<noscript><button type="submit"[^>]*>\s*Apply filters`).MatchString(body) {
		t.Errorf("Apply filters shown %d times, or outside noscript", got)
	}

	f.activity.add(logEntry(1, "/v1/contas-receber", 200), logEntry(2, "/v1/contas-receber", 429))
	query := url.Values{"credential": {"partner"}, "account": {"north"}, "operation": {listReceivables}, "status": {"errors"}, "period": {"24h"}}
	body = f.get("/log?"+query.Encode(), http.StatusOK)
	filter := f.activity.filters[len(f.activity.filters)-1]
	if filter.CredentialID != "partner" || filter.AccountSlug != "north" || filter.OperationID != listReceivables ||
		filter.MinStatus != 400 || filter.MaxStatus != 599 || time.Since(filter.Since) < 23*time.Hour || time.Since(filter.Since) > 25*time.Hour ||
		filter.Limit != admin.RequestPageSize+1 {
		t.Fatalf("filter = %+v", filter)
	}
	mustContain(t, "filtered log", body, "Listar contas a receber", "Collection partner", "429", "1.2 s", "Clear filters",
		`href="/operator/log/2?`, `value="partner" selected`, `value="errors" selected`)

	f.get("/log?credential=none&status=nonsense&period=forever", http.StatusOK)
	filter = f.activity.filters[len(f.activity.filters)-1]
	if !filter.Anonymous || filter.CredentialID != "" || filter.MinStatus != 0 || !filter.Since.IsZero() {
		t.Fatalf("anonymous filter = %+v", filter)
	}

	f.get("/log?period=custom&from=2026-11-01T08:00&to=2026-11-02T09:30&live=1", http.StatusOK)
	filter = f.activity.filters[len(f.activity.filters)-1]
	if filter.Since != time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC) || filter.Until.Truncate(time.Minute) != time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC) {
		t.Fatalf("custom filter = %+v", filter)
	}
	body = f.get("/log?period=custom&from=2026-11-01+08%3A00&to=2026-11-02+09%3A30", http.StatusOK)
	typed := f.activity.filters[len(f.activity.filters)-1]
	if typed.Since != filter.Since || typed.Until != filter.Until {
		t.Fatalf("typed dates changed the UTC range: %+v", typed)
	}
	mustContain(t, "typed dates", body, `type="text" value="2026-11-01 08:00"`, `popovertarget="from-calendar"`, `aria-label="Open calendar for From"`, `Apply filters`)

	before := len(f.activity.filters)
	body = f.get("/log?period=custom&from=2026-11-02T08:00&to=2026-11-01T08:00", http.StatusBadRequest)
	mustContain(t, "reversed period", body, "The end is before the start.", `aria-invalid="true"`)
	body = f.get("/log?period=custom&from=yesterday", http.StatusBadRequest)
	mustContain(t, "bad date", body, "Enter a date and a time.")
	if len(f.activity.filters) != before {
		t.Fatal("an invalid period queried the log")
	}
}

// A change of a filter replaces the list in place; the controls send the form.
func TestAccessLogFiltersApplyAtOnce(t *testing.T) {
	f := newActivityFixture(t)
	f.activity.add(logEntry(1, "/v1/contas-receber", 200), logEntry(2, "/v1/contas-receber", 429))
	const send = `@get(&#34;/operator/log&#34;, {contentType: &#39;form&#39;})`
	page := f.get("/log?period=custom", http.StatusOK)
	for id, event := range map[string]string{
		"credential": "data-on:change", "account": "data-on:change", "operation": "data-on:change",
		"status": "data-on:change", "period": "data-on:change",
		"from": "data-on:input__debounce.500ms", "to": "data-on:input__debounce.500ms",
	} {
		control := regexp.MustCompile(`<(select|input)[^>]* id="` + id + `"[^>]*>`).FindString(page)
		if !strings.Contains(control, event+`="`+send+`"`) {
			t.Errorf("%s does not apply on %s: %s", id, event, control)
		}
		if strings.HasPrefix(control, "<input") && !strings.Contains(control, "evt.key === &#39;Enter&#39;") {
			t.Errorf("%s does not apply on Enter", id)
		}
		if strings.HasPrefix(control, "<input") && !strings.Contains(control, `data-on:date-chosen="`+send+`"`) {
			t.Errorf("%s does not apply a date picker choice", id)
		}
	}

	// Datastar sends the whole form, empty fields too.
	body := openRow(t, f.handler, "/log?credential=&account=north&operation=&status=errors&period=&from=&to=", f.session)
	mustContain(t, "filtered", body, "datastar-patch-elements", `<section id="log"`, `value="errors" selected`, `id="log-rows"`,
		`history.replaceState(null, &#39;&#39;, &#34;/operator/log?account=north\u0026status=errors&#34;)`,
		`href="/operator/log"`, `getElementById(&#34;credential&#34;).focus(), @get(&#34;/operator/log&#34;)`, "Clear filters")
	mustNotContain(t, "filtered", body, "<html", "log-stream")
	if filter := f.activity.filters[len(f.activity.filters)-1]; filter.AccountSlug != "north" || filter.MinStatus != 400 || filter.OlderThanID != 0 {
		t.Fatalf("filter = %+v", filter)
	}

	// A live view follows the new filters, and clearing them keeps it live.
	body = openRow(t, f.handler, "/log?live=1&account=north", f.session)
	mustContain(t, "live", body, `id="log-stream"`, `/operator/log/stream?account=north&#34;`, "requestCancellation: &#39;cleanup&#39;",
		`name="live" value="1"`, `href="/operator/log?live=1"`, `focus(), @get(&#34;/operator/log?live=1&#34;)`)

	// A wrong period says why, and does not take the focus.
	body = openRow(t, f.handler, "/log?period=custom&from=2026-11-02T08:00&to=2026-11-01T08:00", f.session)
	mustContain(t, "wrong period", body, "The end is before the start.", `aria-invalid="true"`, "log-address")
	mustNotContain(t, "wrong period", body, "el.focus()", "autofocus", `id="log-results"`)
}

func TestAccessLogPaging(t *testing.T) {
	f := newActivityFixture(t)
	for id := range int64(admin.RequestPageSize + 1) {
		f.activity.add(logEntry(id+1, "/v1/contas-receber", 200))
	}
	body := f.get("/log?account=north", http.StatusOK)
	mustContain(t, "first page", body, "Older requests", `href="/operator/log?account=north&amp;before=2"`)
	if n := strings.Count(body, `id="log-row-`); n != admin.RequestPageSize {
		t.Fatalf("rows = %d", n)
	}
	body = f.get("/log?account=north&before=2", http.StatusOK)
	mustContain(t, "second page", body, "Newest requests")
	if filter := f.activity.filters[len(f.activity.filters)-1]; filter.OlderThanID != 2 {
		t.Fatalf("filter = %+v", filter)
	}
}

func TestRequestPage(t *testing.T) {
	f := newActivityFixture(t)
	f.activity.add(logEntry(7, "/v1/contas-receber", 200))
	body := openRow(t, f.handler, "/log/7?account=north", f.session)
	mustContain(t, "request", body, "Listar contas a receber", "20 Nov 2026 10:00:07 UTC", "Collection partner", "olgw_partner1…",
		"North Store", "192.0.2.9", "1.2 s", "512 bytes", "request-/v1/contas-receber", "nomeCliente=Maria Teste", "situacao=atrasadas",
		`href="/operator/log?account=north"`, `href="/operator/credentials/partner"`)
	f.get("/log/8", http.StatusNotFound)
	f.get("/log/abc", http.StatusNotFound)
}

// liveClient reads a live view from a real server, which can flush.
func (f activityFixture) live(path string) (*bufio.Scanner, *http.Response) {
	f.t.Helper()
	server := httptest.NewServer(f.handler)
	f.t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(f.t.Context(), 5*time.Second)
	f.t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/operator"+path, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	req.AddCookie(f.session)
	req.Header.Set("Datastar-Request", "true")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = res.Body.Close() })
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(nil, 1<<20)
	return scanner, res
}

// until reads the stream up to a line with fragment and returns what it read.
// An empty fragment reads to the end of the stream.
func until(t *testing.T, scanner *bufio.Scanner, fragment string) string {
	t.Helper()
	var read strings.Builder
	for scanner.Scan() {
		read.WriteString(scanner.Text() + "\n")
		if fragment != "" && strings.Contains(scanner.Text(), fragment) {
			return read.String()
		}
	}
	if fragment != "" || scanner.Err() != nil {
		t.Fatalf("stream ended without %q: %v\n%s", fragment, scanner.Err(), read.String())
	}
	return read.String()
}

func TestLiveViewSendsNewRequestsAndStops(t *testing.T) {
	f := newActivityFixture(t)
	f.activity.add(logEntry(1, "/v1/contas-receber", 200))
	body := f.get("/log?live=1&account=north", http.StatusOK)
	mustContain(t, "live page", body, "Stop live view", `href="/operator/log?account=north"`, `data-init="@get(&#34;/operator/log/stream?account=north&#34;, {openWhenHidden: true, retry: &#39;never&#39;, requestCancellation: &#39;cleanup&#39;})"`)

	scanner, res := f.live("/log/stream?account=north")
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream = %d %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	until(t, scanner, `id="log-row-1"`)
	f.activity.add(logEntry(2, "/v1/contas-receber", 500))
	read := until(t, scanner, `id="log-row-2"`)
	mustContain(t, "update", read, "datastar-patch-elements", `id="log-results"`)
	close(f.stopping)
	until(t, scanner, "")
}

func TestLiveViewEndsWithTheSession(t *testing.T) {
	f := newActivityFixture(t)
	scanner, _ := f.live("/log/stream")
	until(t, scanner, `id="log-results"`)
	f.users.expireSessions()
	until(t, scanner, `"goto":"/operator/login"`)
	until(t, scanner, "")
}

// A Datastar request follows no redirect to a page: it gets the next address.
func TestDatastarRequestWithoutSessionGoesToLogin(t *testing.T) {
	f := newActivityFixture(t)
	req := newFormRequest(http.MethodGet, "/operator/log/stream", nil)
	req.Header.Set("Datastar-Request", "true")
	res := serve(f.handler, req)
	mustContain(t, "stream without a session", res.Body.String(), "datastar-patch-signals", `"goto":"/operator/login"`)
	mustNotContain(t, "stream without a session", res.Body.String(), "<html", "log-results")
}

func TestLiveViewRefusesAPastPeriod(t *testing.T) {
	f := newActivityFixture(t)
	body := f.get("/log?period=custom&to=2026-11-01T08:00&live=1", http.StatusOK)
	mustNotContain(t, "past period", body, "live view", "log/stream")
	f.get("/log/stream?period=custom&to=2026-11-01T08:00", http.StatusBadRequest)
}

func TestUsagePage(t *testing.T) {
	f := newActivityFixture(t)
	body := f.get("/usage", http.StatusOK)
	mustContain(t, "empty usage", body, "No requests in this period.", "Olist requests by account", "Share", "50% (default)", "Read rate", "Write rate", "Read-through", `href="/operator/accounts/north"`)
	if count := strings.Count(body, `class="tabular-nums">1</dd>`); count != 4 {
		t.Fatalf("lanes showing one upstream request = %d, want 4", count)
	}
	if age := time.Since(f.activity.since); age < 23*time.Hour || age > 25*time.Hour {
		t.Fatalf("default period starts %v ago", age)
	}
	f.activity.usage = admin.Usage{
		Credentials: []storage.Usage{{ID: "partner", Name: "Collection partner", Requests: 40, Errors: 7, RateLimited: 3}, {Requests: 2, Errors: 2}},
		Accounts:    []storage.Usage{{ID: "north", Name: "North Store", Requests: 38}},
	}
	body = f.get("/usage?period=7d", http.StatusOK)
	mustContain(t, "usage", body, "By credential", "By account", "Collection partner", "North Store", "No valid credential", ">40</td>",
		`href="/operator/log?credential=partner&amp;period=7d"`, `href="/operator/log?credential=partner&amp;period=7d&amp;status=429"`,
		`href="/operator/log?credential=partner&amp;period=7d&amp;status=errors"`, `href="/operator/log?credential=none&amp;period=7d"`,
		`href="/operator/log?account=north&amp;period=7d"`, `aria-current="true"`, `aria-label="3 rate limited requests of Collection partner"`)
	if age := time.Since(f.activity.since); age < 6*24*time.Hour {
		t.Fatalf("7 day period starts %v ago", age)
	}
}

func TestAuditPage(t *testing.T) {
	f := newActivityFixture(t)
	empty := f.get("/audit", http.StatusOK)
	mustContain(t, "empty audit", empty, `role="status"`,
		"No actions yet. They show here when an operator changes an account, a credential or a user.",
		`data-indicator:filtering`, `data-attr:aria-busy="$filtering"`, "Apply filters")
	mustNotContain(t, "empty audit", empty, "Newest actions", "audit-address", "No actions match these filters.")
	disabled := regexp.MustCompile(`<button type="button" class="[^"]*" disabled><svg aria-hidden="true"[^>]*>[^<]*(?:<path[^>]*></path>\s*)*</svg>\s*Clear filters`)
	if !disabled.MatchString(empty) {
		t.Error("Clear filters is not disabled at the default audit filters")
	}

	at := time.Now().Add(-3 * time.Hour)
	f.activity.audit = []storage.AuditEntry{
		{ID: 9, OccurredAt: at, Actor: "operator", Action: "credential.revoke", Target: "partner", TargetKind: "credential", TargetName: "Collection partner", TargetRef: "partner", ClientIP: "192.0.2.4"},
		{ID: 8, OccurredAt: at, Actor: "operator", Action: "account.disable", Target: "a-id", TargetKind: "account", TargetName: "North <Store>", TargetRef: "north"},
		{ID: 7, OccurredAt: at, Actor: "operator", Action: "account.delete", Target: "deleted-id"},
		{ID: 6, OccurredAt: at, Action: "user.create", Target: "u-id", TargetKind: "user", TargetName: "second"},
		{ID: 5, OccurredAt: at, Action: "something.new"},
	}
	body := f.get("/audit?before=10", http.StatusOK)
	mustContain(t, "audit", body, "Revoked credential", "By operator", "3 h ago", "192.0.2.4", `href="/operator/credentials/partner"`,
		`href="/operator/accounts/north"`, "North &lt;Store&gt;", "removed, ID", "deleted-id", "Created user", "By no signed-in user", "something.new", "Newest actions")
	mustNotContain(t, "audit", body, "Older actions")
	if f.activity.auditFilter.OlderThanID != 10 {
		t.Fatalf("filter = %+v", f.activity.auditFilter)
	}
	for id := range int64(admin.AuditPageSize + 1) {
		f.activity.audit = append(f.activity.audit, storage.AuditEntry{ID: 100 + id, OccurredAt: at, Action: "user.login"})
	}
	mustContain(t, "long audit", f.get("/audit", http.StatusOK), "Older actions")
}

func TestAuditActionsMapToAuditKinds(t *testing.T) {
	for action := range auditActions {
		prefix, _, ok := strings.Cut(action, ".")
		if !ok || !slices.ContainsFunc(auditKinds, func(k auditKind) bool { return k.key != "" && k.key == prefix }) {
			t.Errorf("auditActions[%q] prefix %q is not listed in auditKinds", action, prefix)
		}
	}
}

func TestAuditFiltersAndPagination(t *testing.T) {
	f := newActivityFixture(t)
	at := time.Now().Add(-time.Hour)
	for id := int64(admin.AuditPageSize + 1); id > 0; id-- {
		f.activity.audit = append(f.activity.audit,
			storage.AuditEntry{ID: 3*id + 2, OccurredAt: at, Actor: "auditor", Action: "user.login"},
			storage.AuditEntry{ID: 3*id + 1, OccurredAt: at, Actor: "guest", Action: "account.rename"},
			storage.AuditEntry{ID: 3 * id, OccurredAt: at, Actor: "auditor", Action: "account.delete", Target: "deleted-id"},
		)
	}
	const path = "/audit?actor=DIT&amp;kind=account"
	const older = "/audit?actor=DIT&amp;before=6&amp;kind=account"
	body := f.get("/audit?kind=account&actor=DIT", http.StatusOK)
	mustContain(t, "filtered audit", body, `method="get" action="/operator/audit"`, `<noscript><button type="submit"`, `name="kind"`, `name="actor"`,
		`data-indicator:filtering`, `data-attr:aria-busy="$filtering"`,
		`data-on:change=`, `data-on:input__debounce.500ms=`, `evt.key === &#39;Enter&#39;`, `value="account" selected`, `value="DIT"`,
		"Older actions", `href="/operator`+older+`"`)
	mustNotContain(t, "filtered audit", body, "Newest actions", "By guest", "Signed in")
	if count := strings.Count(body, "Deleted account"); count != admin.AuditPageSize {
		t.Fatalf("audit rows = %d", count)
	}
	wantFilter := storage.AuditFilter{Kind: "account", Actor: "DIT", Limit: admin.AuditPageSize + 1}
	if filter := f.activity.auditFilter; filter != wantFilter {
		t.Fatalf("filter = %+v, want %+v", filter, wantFilter)
	}

	// Plain GET on page 2 keeps filters in Newest actions inside #audit-results after </form>.
	body = f.get("/audit?kind=account&actor=DIT&before=6", http.StatusOK)
	mustContain(t, "older audit", body, "Newest actions", "Deleted account", `href="/operator`+path+`"`)
	mustNotContain(t, "older audit", body, "Older actions", "By guest", "Signed in")
	if count := strings.Count(body, "Deleted account"); count != 1 {
		t.Fatalf("older audit rows = %d", count)
	}
	formEnd := strings.Index(body, "</form>")
	resultsStart := strings.Index(body, `id="audit-results"`)
	newestPos := strings.Index(body, "Newest actions")
	rowsPos := strings.Index(body, `id="audit-rows"`)
	if !(formEnd > 0 && resultsStart > formEnd && newestPos > resultsStart && rowsPos > newestPos) {
		t.Errorf("reading order wrong: formEnd=%d resultsStart=%d newestPos=%d rowsPos=%d", formEnd, resultsStart, newestPos, rowsPos)
	}

	// Append-only SSE patch must not include Newest actions or audit-address.
	body = openRow(t, f.handler, "/audit?kind=account&actor=DIT&before=6", f.session)
	mustContain(t, "append audit", body, "selector #audit-rows", "mode append", "Deleted account", `id="audit-more"`)
	mustNotContain(t, "append audit", body, "Older actions", "Newest actions", "audit-address", `<section id="audit"`)

	// Live SSE filter patch replaces #audit, syncs URL, and drops Newest actions.
	body = openRow(t, f.handler, "/audit?kind=user&actor=DIT", f.session)
	mustContain(t, "live filters", body, `<section id="audit"`, `value="user" selected`, "Signed in",
		`history.replaceState(null, &#39;&#39;, &#34;/operator/audit?actor=DIT\u0026kind=user&#34;)`)
	mustNotContain(t, "live filters", body, "<html", "Deleted account", "Newest actions")

	// Raw actor input preserves surrounding spaces while trimming for storage query.
	body = openRow(t, f.handler, "/audit?kind=account&actor=+DIT+", f.session)
	mustContain(t, "raw actor", body, `value=" DIT "`, "Deleted account")
	if f.activity.auditFilter.Actor != "DIT" {
		t.Fatalf("trimmed query actor = %q, want %q", f.activity.auditFilter.Actor, "DIT")
	}

	// Unknown category falls back to All.
	body = f.get("/audit?kind=unknown&actor=guest&before=-1", http.StatusOK)
	mustContain(t, "unknown kind", body, `value="" selected`, "Renamed account")
	mustNotContain(t, "unknown kind", body, "Newest actions")
	if filter := f.activity.auditFilter; filter.Kind != "" || filter.Actor != "guest" || filter.OlderThanID != 0 {
		t.Fatalf("unknown kind filter = %+v", filter)
	}
}

func TestAuditEmptyStatesAndUnsafeInput(t *testing.T) {
	f := newActivityFixture(t)
	const actor = `"><script>alert(1)</script>%_&`
	path := "/audit?" + url.Values{"actor": {actor}, "kind": {"credential"}}.Encode()
	for _, body := range []string{f.get(path, http.StatusOK), openRow(t, f.handler, path, f.session)} {
		mustContain(t, "empty filtered audit", body, `role="status"`, "No actions match these filters.",
			`href="/operator/audit"`, "Clear filters", `&lt;script&gt;alert(1)&lt;/script&gt;`, `value="credential" selected`)
		mustNotContain(t, "empty filtered audit", body, "No actions yet.", "<script>alert(1)</script>")
	}
	if filter := f.activity.auditFilter; filter.Actor != actor || filter.Kind != "credential" {
		t.Fatalf("filter = %+v", filter)
	}

	// Paged empty state includes Clear filters and Newest actions.
	pagedEmpty := f.get("/audit?before=999", http.StatusOK)
	mustContain(t, "empty paged audit", pagedEmpty, `role="status"`, "No actions match these filters.", "Clear filters", "Newest actions")
	mustNotContain(t, "empty paged audit", pagedEmpty, "No actions yet.")

	// Invalid UTF-8 and NUL do not 500 and are preserved raw in the input without rewriting.
	bad := f.get("/audit?actor=%00%FF", http.StatusOK)
	mustContain(t, "invalid utf8 actor", bad, `role="status"`, "No actions match these filters.", "Clear filters", "value=\"\x00\xff\"")
	mustNotContain(t, "invalid utf8 actor", bad, "\uFFFD")
}
