package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// syncStore is a fake of the queries of the sync page.
type syncStore struct {
	accounts []storage.AccountSummary
	coverage []storage.Coverage
	paused   []string
	err      error

	jobs   []storage.SyncJob
	counts []storage.ReplicaCount
	// loaded is what each load saved recently.
	loaded int64
	retry  func(string, string, []string, storage.AuditEvent) error
}

func (s *syncStore) AccountSummaries(context.Context) ([]storage.AccountSummary, error) {
	return s.accounts, s.err
}

func (s *syncStore) ReplicaCoverage(context.Context) ([]storage.Coverage, error) {
	return s.coverage, nil
}

func (s *syncStore) RetryUnavailableResource(_ context.Context, slug, resource string, kinds []string, event storage.AuditEvent) error {
	return s.retry(slug, resource, kinds, event)
}

func (s *syncStore) PausedAccounts(context.Context) ([]string, error) { return s.paused, nil }

func (s *syncStore) SyncJobs(context.Context) ([]storage.SyncJob, error) {
	return s.jobs, nil
}

func (s *syncStore) ReplicaCounts(context.Context) ([]storage.ReplicaCount, error) {
	return s.counts, nil
}

func (s *syncStore) ReplicaLoadedSince(context.Context, string, replica.Resource, bool, time.Time) (int64, error) {
	return s.loaded, nil
}

// add registers an account with the same coverage for every resource; a nil row
// means that no sync ran.
func (s *syncStore) add(account storage.AccountSummary, row *storage.Coverage) {
	s.accounts = append(s.accounts, account)
	if row != nil {
		for _, resource := range replica.SyncedResources() {
			s.cover(account, resource, row)
		}
	}
}

// cover records the coverage of one resource of an account.
func (s *syncStore) cover(account storage.AccountSummary, resource replica.Resource, row *storage.Coverage) {
	one := *row
	one.AccountID, one.Resource = account.ID, resource.Name
	s.coverage = slices.DeleteFunc(s.coverage, func(c storage.Coverage) bool { return c.AccountID == one.AccountID && c.Resource == one.Resource })
	s.coverage = append(s.coverage, one)
}

func newSyncFixture(t *testing.T) (credentialsFixture, *syncStore) {
	t.Helper()
	_, users := testUsers(t)
	store := &syncStore{}
	handler := New(Options{
		Base: "/operator", ConsentOrigin: "https://consent.example", Secure: true, Users: users, Sync: admin.NewSync(store),
	})
	session, csrf := signInSession(t, handler, "/operator")
	return credentialsFixture{t: t, handler: handler, session: session, csrf: csrf}, store
}

// listRow is the row of one account in the Sync list.
func listRow(t *testing.T, body, slug string) string {
	t.Helper()
	_, rest, found := strings.Cut(body, `<li id="sync-row-`+slug+`"`)
	if !found {
		t.Fatalf("no row of %s", slug)
	}
	row, _, _ := strings.Cut(rest, "</li>")
	return row
}

// detail is the dialog that a click on the row of an account gets.
func (f credentialsFixture) detail(slug string) string {
	f.t.Helper()
	return openRow(f.t, f.handler, "/sync/"+slug, f.session)
}

func synced(ago time.Duration, lastError string) *storage.Coverage {
	last, lag := time.Now().Add(-ago), 5*time.Second
	return &storage.Coverage{InitialLoadDone: true, Lag: &lag, LastError: lastError, ListReady: true, ListObservedAt: &last}
}

func resourceProgressText(current int) string {
	return fmt.Sprintf("%d of %d resources up to date", current, len(replica.SyncedResources()))
}

func resourceProgressBar(current int) string {
	return fmt.Sprintf(`max="%d" value="%d"`, len(replica.SyncedResources()), current)
}

func TestSyncPageStates(t *testing.T) {
	f, store := newSyncFixture(t)
	store.add(summary("current", "Current Store", accounts.StatusActive), synced(4*time.Minute, ""))
	// Older than the longest fresh period, so every resource class is behind.
	store.add(summary("behind", "Behind Store", accounts.StatusActive), synced(72*time.Hour, ""))
	store.add(summary("failed", "Failed Store", accounts.StatusActive), synced(2*time.Minute, replica.CoverageSyncFailed))
	store.add(summary("loading", "Loading Store", accounts.StatusActive), &storage.Coverage{})
	store.add(summary("fresh", "Fresh Store", accounts.StatusActive), nil)
	store.add(summary("pending", "Pending Store", accounts.StatusPendingAuthorization), nil)
	store.add(summary("reauth", "Reauth Store", accounts.StatusReauthorizationRequired), synced(5*time.Hour, replica.CoverageAuthorizationRequired))
	store.add(summary("stopped", "Stopped Store", accounts.StatusDisabled), synced(72*time.Hour, replica.CoverageSyncFailed))
	rejected := summary("rejected", "Rejected Store", accounts.StatusPendingAuthorization)
	rejected.Failure = accounts.FailureClient
	store.add(rejected, nil)
	store.add(summary("resuming", "Resuming Store", accounts.StatusActive), synced(time.Minute, replica.CoverageAuthorizationRequired))
	store.paused = []string{"id-reauth", "id-resuming"}

	body := f.get("/sync", http.StatusOK)
	mustContain(t, "page", body, `href="/operator/sync" aria-current="page"`, "3 up to date · 1 loading · 5 need attention", "Filter accounts")
	// The list holds one status and one fact; the rest is in the dialog.
	mustNotContain(t, "page", body, "<form method=\"post\" action=\"/operator/accounts", "List incomplete", "A sync attempt failed")

	actions := []string{"Authorize in Olist", "Reauthorize in Olist", "Enable account"}
	for slug, want := range map[string]struct {
		row, detail []string
		action      string
	}{
		"current":  {row: []string{">Current<", resourceProgressText(len(replica.SyncedResources())), resourceProgressBar(len(replica.SyncedResources()))}, detail: []string{resourceProgressText(len(replica.SyncedResources())), resourceProgressBar(len(replica.SyncedResources())), ">4 min ago<", "List age 4 min"}},
		"behind":   {row: []string{"Needs attention", fmt.Sprintf("%d behind", len(replica.SyncedResources())), resourceProgressText(0), "3 d old"}, detail: []string{resourceProgressText(0), ">Behind<", ">3 d ago<"}},
		"failed":   {row: []string{"Needs attention", resourceProgressText(len(replica.SyncedResources())), fmt.Sprintf("%d failed", len(replica.SyncedResources()))}, detail: []string{resourceProgressText(len(replica.SyncedResources())), ">Current<", ">Orders, Receivables", "The sync retries by itself. This message clears when the sync works again."}},
		"loading":  {row: []string{">Loading<", resourceProgressText(0)}, detail: []string{resourceProgressText(0), ">Incomplete<", "List incomplete"}},
		"fresh":    {row: []string{">Not started<", resourceProgressText(0)}, detail: []string{resourceProgressText(0), ">Not started<"}},
		"pending":  {row: []string{"Pending authorization", "Sync waits for authorization"}, detail: []string{">Not started<"}, action: "Authorize in Olist"},
		"reauth":   {row: []string{"Reauthorization required", "Sync jobs paused"}, detail: []string{">Behind<", "Olist no longer accepts the tokens."}, action: "Reauthorize in Olist"},
		"stopped":  {row: []string{"Disabled", "Sync stopped"}, detail: []string{"The account is disabled.", "A sync attempt failed", "clears when the sync works again"}, action: "Enable account"},
		"rejected": {row: []string{"Olist rejected the client ID or secret"}, detail: []string{"Edit them, then authorize."}},
		"resuming": {row: []string{"Sync jobs paused"}, detail: []string{"resume within a minute", "Olist asked for a new authorization.", "This message clears when the sync works again."}},
	} {
		row := listRow(t, body, slug)
		mustContain(t, slug, row, want.row...)
		mustContain(t, slug, row, `href="/operator/sync/`+slug+`"`)
		detail := f.detail(slug)
		mustContain(t, slug, detail, want.detail...)
		if slug == "pending" || slug == "reauth" || slug == "stopped" || slug == "rejected" {
			mustNotContain(t, slug, row, "resources up to date", "<progress")
			mustNotContain(t, slug, detail, "resources up to date", "<progress")
		}
		mustContain(t, slug, detail, `href="/operator/accounts/`+slug+`"`)
		for _, action := range actions {
			if got := strings.Contains(detail, action); got != (action == want.action) {
				t.Errorf("%s: action %q shown = %v", slug, action, got)
			}
		}
		if got := strings.Count(detail, "Open account"); got != 1 {
			t.Errorf("%s: %d actions to open the account", slug, got)
		}
	}
	for _, slug := range []string{"current", "behind", "loading", "fresh", "pending"} {
		mustNotContain(t, slug, f.detail(slug), "A sync attempt failed")
	}
	mustNotContain(t, "current", listRow(t, body, "current"), "old")
	mustNotContain(t, "fresh", f.detail("fresh"), "Initial load", "Synced", "Sync waits")
	mustNotContain(t, "current", f.detail("current"), "Sync jobs paused", "<form")
	// The pause note already says why the authorization is missing.
	mustNotContain(t, "reauth", f.detail("reauth"), "A sync attempt failed")
	mustNotContain(t, "stopped", f.detail("stopped"), "retries by itself")
	// The recorded text is a category; the page words it itself. (The other
	// recorded text is part of the badge "Reauthorization required".)
	mustNotContain(t, "page", body, replica.CoverageSyncFailed)
	mustContain(t, "reauthorize form", f.detail("reauth"),
		`action="/operator/accounts/reauth/authorize"`, `name="csrf" value="`+f.csrf+`"`)
	mustContain(t, "enable form", f.detail("stopped"), `action="/operator/accounts/stopped/enable"`)

	// The account dialog that "Open account" puts in place of this one keeps the
	// address of the Sync list to return to.
	mustContain(t, "detail patch", f.detail("current"), `data-preserve-attr="data-back"`, `max-w-[60rem]`)

	// The address of a detail shows the list with the dialog over it.
	loaded := f.get("/sync/behind", http.StatusOK)
	mustContain(t, "loaded detail", loaded, `id="detail-dialog"`, `max-w-[60rem]`, `data-back="/operator/sync"`, `<li id="sync-row-current"`)
	f.get("/sync/unknown", http.StatusNotFound)
}

func TestSyncPageNamesResourcesInWords(t *testing.T) {
	f, store := newSyncFixture(t)
	store.add(summary("north", "North Store", accounts.StatusActive), synced(time.Minute, ""))
	detail := f.detail("north")
	for _, resource := range replica.SyncedResources() {
		if got := strings.Count(detail, ">"+resource.Label+"<"); got != 1 {
			t.Errorf("label %q shown %d times", resource.Label, got)
		}
		mustNotContain(t, "raw name", detail, ">"+resource.Name+"<")
	}
}

func TestSyncPageExplainsFailuresOncePerCause(t *testing.T) {
	f, store := newSyncFixture(t)
	account := summary("north", "North Store", accounts.StatusActive)
	store.add(account, synced(time.Minute, ""))
	store.cover(account, replica.Orders, synced(time.Minute, replica.CoverageSyncFailed))
	store.cover(account, replica.Receivables, synced(time.Minute, replica.Receivables.SyncFailure()))
	store.cover(account, replica.Payables, synced(time.Minute, replica.CoverageAuthorizationRequired))
	row := listRow(t, f.get("/sync", http.StatusOK), "north")
	mustContain(t, "row", row, "2 failed")
	mustNotContain(t, "row", row, "Orders", "Receivables", "Payables")
	detail := f.detail("north")
	mustContain(t, "notices", detail,
		">Orders, Receivables</span>", ">Payables</span>", "The account is authorized now")
	for text, want := range map[string]int{"A sync attempt failed": 2, "The sync retries by itself.": 1} {
		if got := strings.Count(detail, text); got != want {
			t.Errorf("%q shown %d times, want %d", text, got, want)
		}
	}
}

func TestSyncPageNeverShowsRecordedText(t *testing.T) {
	f, store := newSyncFixture(t)
	const recorded = `status 500: {"access_token":"fake-upstream-secret","cliente":"Maria Teste"}`
	account := summary("north", "North Store", accounts.StatusActive)
	store.add(account, synced(time.Minute, ""))
	store.cover(account, replica.Orders, synced(time.Minute, recorded))
	body := f.get("/sync", http.StatusOK)
	mustContain(t, "failure", listRow(t, body, "north"), ">1 failed<")
	mustContain(t, "summary", body, "1 up to date · 0 loading · 1 needs attention")
	for _, page := range []string{body, f.detail("north")} {
		mustNotContain(t, "failure", page, "status 500", "fake-upstream-secret", "Maria Teste", "access_token")
	}
}

func TestSyncPageOrderNamesAndEmpty(t *testing.T) {
	f, store := newSyncFixture(t)
	empty := f.get("/sync", http.StatusOK)
	mustContain(t, "empty", empty, "No accounts yet.", `href="/operator/add"`)
	mustNotContain(t, "empty", empty, "attention", "Filter accounts")

	store.add(summary("a_west", "West Store", accounts.StatusActive), synced(0, ""))
	store.add(summary("b_twin", "East Store", accounts.StatusActive), synced(0, ""))
	store.add(summary("c_twin", "east store", accounts.StatusActive), synced(0, ""))
	body := f.get("/sync", http.StatusOK)
	mustContain(t, "healthy", body, "3 up to date · 0 loading · 0 need attention")
	if first, last := strings.Index(body, "sync-row-b_twin"), strings.Index(body, "sync-row-a_west"); first > last {
		t.Error("accounts are not in the order of their names")
	}
	mustContain(t, "shared name", listRow(t, body, "b_twin"), ">b_twin</code>")
	mustNotContain(t, "unique name", listRow(t, body, "a_west"), "<code")

	// No account ID can take the ID of the page heading.
	store.add(summary("title", "Title Store", accounts.StatusActive), nil)
	if body := f.get("/sync", http.StatusOK); strings.Count(body, `id="sync-title"`) != 1 {
		t.Error("the page heading ID is not unique")
	}
}

func TestSyncPageAccess(t *testing.T) {
	f, store := newSyncFixture(t)
	res := sendForm(f.handler, http.MethodGet, "/operator/sync", nil)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/operator/login?next=%2Foperator%2Fsync" {
		t.Fatalf("signed out: %d %q", res.Code, res.Header().Get("Location"))
	}
	// The authorize forms of the page lead to the Olist consent page.
	res = sendForm(f.handler, http.MethodGet, "/operator/sync", nil, f.session)
	if policy := res.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "form-action 'self' https://consent.example") {
		t.Fatalf("policy = %q", policy)
	}
	store.err = errors.New("database down")
	body := f.get("/sync", http.StatusInternalServerError)
	mustNotContain(t, "unavailable", body, "database down")
}

func TestSyncPageShowsLoadProgress(t *testing.T) {
	f, store := newSyncFixture(t)
	account := summary("north", "North Store", accounts.StatusActive)
	store.add(account, &storage.Coverage{})
	job := func(resource replica.Resource, checkpoint replicasync.Checkpoint) {
		saved, err := json.Marshal(checkpoint)
		if err != nil {
			t.Fatal(err)
		}
		store.jobs = append(store.jobs, storage.SyncJob{AccountID: account.ID, Kind: replicasync.JobKind(resource), Checkpoint: saved})
	}
	hour := time.Now().Add(-time.Hour)
	job(replica.Orders, replicasync.Checkpoint{Stage: replicasync.StageList, Sweep: 1, Offset: 1200, Total: 3400, Started: hour})
	job(replica.Receivables, replicasync.Checkpoint{Stage: replicasync.StageDetail, Sweep: 1, Offset: 860, Total: 860, Started: hour})
	job(replica.Contacts, replicasync.Checkpoint{Stage: replicasync.StageList, Sweep: 1, Started: hour})
	store.counts = []storage.ReplicaCount{
		{AccountID: account.ID, Resource: replica.Orders.Name, Records: 1200, Listed: 1200, Pending: 1200},
		{AccountID: account.ID, Resource: replica.Receivables.Name, Records: 860, Listed: 860, Pending: 320},
		{AccountID: account.ID, Resource: replica.Contacts.Name, Records: 1},
	}
	// 100 records in 10 minutes: 2,200 left in the order list, 320 receivables.
	store.loaded = 100

	row := listRow(t, f.get("/sync", http.StatusOK), "north")
	const load = "Orders · 35% of list · about 3 h left · 2 more loading"
	mustContain(t, "row", row, ">Loading<", resourceProgressText(0), load, `max="3400"`, `value="1200"`, `aria-label="Orders initial load"`)
	if got := strings.Count(row, "<progress"); got != 1 {
		t.Errorf("%d bars in the row", got)
	}
	detail := f.detail("north")
	mustContain(t, "detail", detail,
		"List: 1,200 of 3,400 (35%) · about 3 h left", "1,200 records<",
		"Details: 540 of 860 (62%) · about 32 min left", `max="860"`, `value="540"`,
		"List: starting", "1 record<", "860 records · Olist reports 860")
	if got := strings.Count(detail, "<progress"); got != 3 {
		t.Errorf("%d bars in the detail", got)
	}
	mustNotContain(t, "no raw checkpoint", detail, "Sweep", "LastFull", "Watermark")

	store.cover(account, replica.Payables, synced(12*time.Hour, ""))
	store.cover(account, replica.Products, synced(time.Minute, replica.CoverageSyncFailed))
	body := f.get("/sync", http.StatusOK)
	mustContain(t, "mixed summary", body, "0 up to date · 1 loading · 1 needs attention")
	row = listRow(t, body, "north")
	mustContain(t, "mixed row", row, "Needs attention", resourceProgressText(1), load,
		`max="3400" value="1200"`, "1 behind · 1 failed")
	mustNotContain(t, "mixed row", row, "Payables", "Products")
	if got := strings.Count(row, `data-slot="badge"`); got != 1 {
		t.Errorf("%d badges in the mixed row", got)
	}
	mustContain(t, "mixed detail", f.detail("north"), resourceProgressText(1), resourceProgressBar(1),
		"List: 1,200 of 3,400 (35%) · about 3 h left", ">Behind<", ">Products</span>")

	// Without a recent load there is no estimate.
	store.loaded = 0
	mustNotContain(t, "stalled", f.detail("north"), " left")
}

func TestSyncDetailShowsPendingWaitAndFailedJobs(t *testing.T) {
	f, store := newSyncFixture(t)
	account := summary("north", "North Store", accounts.StatusActive)
	store.add(account, synced(time.Minute, ""))
	mustNotContain(t, "healthy", f.detail("north"), "pending detail", " job ")

	waiting := time.Now().Add(-3 * time.Hour)
	store.counts = []storage.ReplicaCount{
		{AccountID: account.ID, Resource: replica.Orders.Name, Records: 5, Listed: 5, Pending: 2, OldestPending: &waiting, Backoff: 1},
	}
	store.jobs = []storage.SyncJob{
		{AccountID: account.ID, Kind: replicasync.JobKind(replica.Orders), Dead: true, LastError: "handler failed"},
		{AccountID: account.ID, Kind: replicasync.DetailJobKind(replica.Orders), LastError: "handler deadline exceeded"},
	}
	mustContain(t, "failing", f.detail("north"), "1 waiting to retry", "Oldest pending detail waits 3 h",
		"List job stopped: handler failed", "Details job failed: handler deadline exceeded")
}

func TestGroupedCounts(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 12480: "12,480", 1234567: "1,234,567", -1000: "-1,000"} {
		if got := grouped(n); got != want {
			t.Errorf("grouped(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestSyncUnavailableRetry(t *testing.T) {
	f, store := newSyncFixture(t)
	account := summary("first", "First Store", accounts.StatusActive)
	store.add(account, synced(time.Minute, ""))
	services := replica.SyncedResource("services")
	store.cover(account, services, synced(72*time.Hour, jobs.ResourceUnavailableReason))
	store.cover(account, replica.StockMovementLogs, &storage.Coverage{DependencyUnavailable: true})
	store.jobs = []storage.SyncJob{{AccountID: account.ID, Kind: replicasync.JobKind(services), LastError: jobs.ResourceUnavailableReason}}

	body := f.detail(account.Slug)
	mustContain(t, "unavailable resources", body, "Unavailable in Olist", "once a week", "Retry now", "Services", "Stock movement logs", `/operator/sync/first/retry`)
	mustNotContain(t, "unavailable resources", body, "A sync attempt failed", "Attempt failed", jobs.ResourceUnavailableReason, "data is behind")

	var calls int
	store.retry = func(slug, resource string, kinds []string, event storage.AuditEvent) error {
		calls++
		if slug != account.Slug || resource != services.Name || !slices.Equal(kinds, []string{replicasync.JobKind(services), replicasync.DetailJobKind(services)}) || event.Action != "account.sync_retry" || event.ActorID == "" {
			t.Errorf("retry = %q, %q, %v, %+v", slug, resource, kinds, event)
		}
		return nil
	}
	const path = "/sync/first/retry"
	values := url.Values{"resource": {services.Name}}
	if res := sendForm(f.handler, http.MethodPost, "/operator"+path, values, f.session); res.Code != http.StatusForbidden {
		t.Errorf("missing CSRF token returned %d", res.Code)
	}
	if res := sendForm(f.handler, http.MethodPost, "/operator"+path, values); res.Code != http.StatusSeeOther || !strings.Contains(res.Header().Get("Location"), "/login") {
		t.Errorf("missing session returned %d and %q", res.Code, res.Header().Get("Location"))
	}
	if code, _, _ := f.post(path, url.Values{"resource": {"invalid"}}); code != http.StatusBadRequest {
		t.Errorf("invalid resource returned %d", code)
	}
	if calls != 0 {
		t.Fatalf("invalid submissions called retry %d times", calls)
	}
	if code, target, _ := f.post(path, values); code != http.StatusSeeOther || target != "/operator/sync/first" || calls != 1 {
		t.Errorf("retry returned %d, %q, with %d calls", code, target, calls)
	}
}
