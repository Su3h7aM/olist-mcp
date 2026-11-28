package web

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// syncStore is a fake of the queries of the sync page.
type syncStore struct {
	accounts []storage.AccountSummary
	coverage []storage.Coverage
	paused   []string
	err      error
}

func (s *syncStore) AccountSummaries(context.Context) ([]storage.AccountSummary, error) {
	return s.accounts, s.err
}

func (s *syncStore) ReplicaCoverage(context.Context) ([]storage.Coverage, error) {
	return s.coverage, nil
}

func (s *syncStore) PausedAccounts(context.Context) ([]string, error) { return s.paused, nil }

// add registers an account; a nil row means that no sync ran.
func (s *syncStore) add(account storage.AccountSummary, row *storage.Coverage) {
	s.accounts = append(s.accounts, account)
	if row != nil {
		row.AccountID, row.Resource = account.ID, replica.Orders.Name
		s.coverage = append(s.coverage, *row)
	}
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

// accountSection is the part of the page about one account.
func accountSection(t *testing.T, body, slug string) string {
	t.Helper()
	_, rest, found := strings.Cut(body, `<section aria-labelledby="sync-account-`+slug+`"`)
	if !found {
		t.Fatalf("no section of %s", slug)
	}
	section, _, _ := strings.Cut(rest, "</section>")
	return section
}

func synced(ago time.Duration, lastError string) *storage.Coverage {
	last, lag := time.Now().Add(-ago), 5*time.Second
	return &storage.Coverage{InitialLoadDone: true, LastSync: &last, Lag: &lag, LastError: lastError}
}

func TestSyncPageStates(t *testing.T) {
	f, store := newSyncFixture(t)
	store.add(summary("current", "Current Store", accounts.StatusActive), synced(4*time.Minute, ""))
	store.add(summary("behind", "Behind Store", accounts.StatusActive), synced(3*time.Hour, ""))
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
	mustContain(t, "page", body, `href="/operator/sync" aria-current="page"`, "5 accounts need attention.", "Lag is the age of the replica data")

	actions := []string{"Authorize in Olist", "Reauthorize in Olist", "Enable account", "Open account"}
	for slug, want := range map[string]struct {
		contains []string
		action   string
	}{
		"current":  {contains: []string{"Orders", "Current", "Done", ">4 min ago<", "4 min"}},
		"behind":   {contains: []string{"Behind", "Done", ">3 h ago<"}},
		"failed":   {contains: []string{"Current", "A sync attempt failed", "The sync retries by itself."}},
		"loading":  {contains: []string{"Incomplete", "Not finished", "Never", "Unknown"}},
		"fresh":    {contains: []string{"Not started"}},
		"pending":  {contains: []string{"Pending authorization", "Not started", "Sync waits for authorization."}, action: "Authorize in Olist"},
		"reauth":   {contains: []string{"Reauthorization required", "Behind", "Sync jobs paused", "Olist no longer accepts the tokens."}, action: "Reauthorize in Olist"},
		"stopped":  {contains: []string{"Disabled", "Sync stopped", "The account is disabled.", "A sync attempt failed", "clears after the next complete sync"}, action: "Enable account"},
		"rejected": {contains: []string{"Olist rejected the client ID or secret.", `href="/operator/accounts/rejected"`}, action: "Open account"},
		"resuming": {contains: []string{"Sync jobs paused", "resume within a minute", "Olist asked for a new authorization."}},
	} {
		section := accountSection(t, body, slug)
		mustContain(t, slug, section, want.contains...)
		mustContain(t, slug, section, `href="/operator/accounts/`+slug+`"`)
		for _, action := range actions {
			if got := strings.Contains(section, action); got != (action == want.action) {
				t.Errorf("%s: action %q shown = %v", slug, action, got)
			}
		}
	}
	for _, slug := range []string{"current", "behind", "loading", "fresh", "pending"} {
		mustNotContain(t, slug, accountSection(t, body, slug), "A sync attempt failed")
	}
	mustNotContain(t, "fresh", accountSection(t, body, "fresh"), "Initial load", "Sync waits")
	// An active account shows no account badge: only its sync state.
	mustNotContain(t, "current", accountSection(t, body, "current"), "Active", "Sync jobs paused", "<form")
	// The pause note already says why the authorization is missing.
	mustNotContain(t, "reauth", accountSection(t, body, "reauth"), "A sync attempt failed")
	mustNotContain(t, "stopped", accountSection(t, body, "stopped"), "retries by itself")
	// The recorded text is a category; the page words it itself. (The other
	// recorded text is part of the badge "Reauthorization required".)
	mustNotContain(t, "page", body, replica.CoverageSyncFailed)
	mustContain(t, "reauthorize form", accountSection(t, body, "reauth"),
		`action="/operator/accounts/reauth/authorize"`, `name="csrf" value="`+f.csrf+`"`)
	mustContain(t, "enable form", accountSection(t, body, "stopped"), `action="/operator/accounts/stopped/enable"`)
}

func TestSyncPageNeverShowsRecordedText(t *testing.T) {
	f, store := newSyncFixture(t)
	const recorded = `status 500: {"access_token":"fake-upstream-secret","cliente":"Maria Teste"}`
	store.add(summary("north", "North Store", accounts.StatusActive), synced(time.Minute, recorded))
	body := f.get("/sync", http.StatusOK)
	mustContain(t, "failure", body, "A sync attempt failed", "1 account needs attention.")
	mustNotContain(t, "failure", body, "status 500", "fake-upstream-secret", "Maria Teste", "access_token")
}

func TestSyncPageOrderNamesAndEmpty(t *testing.T) {
	f, store := newSyncFixture(t)
	empty := f.get("/sync", http.StatusOK)
	mustContain(t, "empty", empty, "No accounts yet.", `href="/operator/add"`)
	mustNotContain(t, "empty", empty, "attention", "Lag is")

	store.add(summary("a_west", "West Store", accounts.StatusActive), synced(0, ""))
	store.add(summary("b_twin", "East Store", accounts.StatusActive), synced(0, ""))
	store.add(summary("c_twin", "east store", accounts.StatusActive), synced(0, ""))
	body := f.get("/sync", http.StatusOK)
	mustContain(t, "healthy", body, "No account needs attention.")
	if first, last := strings.Index(body, "sync-account-b_twin"), strings.Index(body, "sync-account-a_west"); first > last {
		t.Error("accounts are not in the order of their names")
	}
	mustContain(t, "shared name", accountSection(t, body, "b_twin"), ">b_twin</code>")
	mustNotContain(t, "unique name", accountSection(t, body, "a_west"), "<code")

	// No account ID can take the ID of the page heading.
	store.add(summary("title", "Title Store", accounts.StatusActive), nil)
	if body := f.get("/sync", http.StatusOK); strings.Count(body, `id="sync-title"`) != 1 {
		t.Error("the page heading ID is not unique")
	}
}

func TestSyncPageAccess(t *testing.T) {
	f, store := newSyncFixture(t)
	res := sendForm(f.handler, http.MethodGet, "/operator/sync", nil)
	if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "/operator/login" {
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
