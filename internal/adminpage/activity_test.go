package adminpage

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/owner"
	"github.com/su3h7am/olist-mcp/internal/syncstate"
)

// fixtureWithNow mirrors newFixture but pins the clock for determinism.
func fixtureWithNow(t *testing.T, now time.Time, accounts func(context.Context) ([]Account, error)) (*Handler, *owner.Manager) {
	t.Helper()
	mgr, err := owner.New(owner.Config{PasswordHash: makeTestHash(t, testPassword), PublicOrigin: testOrigin})
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{Owner: mgr, Connect: testConnectHandler(t, mgr), Accounts: accounts, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return h, mgr
}

// activityAccounts builds the live-activity fixture with its coverage read
// from a real replica database: the orders endpoint is done and the products
// endpoint is running, so the status cells read "complete" and "partial".
func activityAccounts(test *testing.T) func(context.Context) ([]Account, error) {
	test.Helper()
	database := openReplicaDB(test, "account-a")
	writeProgress(test, database, "account-a", "orders", "done", "")
	writeProgress(test, database, "account-a", "products", "running", "")
	orders := coverageRow(test, database, "account-a", "orders")
	products := coverageRow(test, database, "account-a", "products")
	now := time.Date(2026, 10, 29, 12, 10, 0, 0, time.UTC)
	return func(context.Context) ([]Account, error) {
		return []Account{
			{
				ID:          "account-a",
				DisplayName: "Main",
				Coverage:    []Coverage{orders, products},
				Activity: syncstate.Account{
					ID: "account-a",
					Resources: []syncstate.Resource{
						{
							Name: "orders", Phase: syncstate.PhaseRunning, Kind: syncstate.KindFull,
							StartedAt: now.Add(-90 * time.Second),
							Progress:  syncstate.Progress{Records: 40, Total: 400, Skipped: 12, Pages: 3},
						},
						{
							Name: "products", Phase: syncstate.PhaseFailed, Kind: syncstate.KindDelta,
							Since:        time.Date(2026, 10, 29, 11, 0, 0, 0, time.UTC),
							LastDuration: 2 * time.Minute,
							Progress:     syncstate.Progress{Records: 5, Pages: 1},
							LastError:    "boom <script>alert(1)</script>",
						},
					},
					Demand: syncstate.Demand{
						MirrorHits: 1, LiveFetches: 2, LiveSearches: 3, Errors: 4, RateLimited: 5,
						LastAt: now.Add(-time.Minute), LastError: "demand blew up",
					},
					Cache:     syncstate.Cache{Queued: 6, Written: 7, Dropped: 8},
					Cycle:     9,
					NextRun:   now.Add(30 * time.Minute),
					Throttled: now.Add(-time.Minute),
					Waiting:   45 * time.Second,
				},
			},
		}, nil
	}
}

func TestDashboardShowsActivity(t *testing.T) {
	now := time.Date(2026, 10, 29, 12, 10, 0, 0, time.UTC)
	h, _ := fixtureWithNow(t, now, activityAccounts(t))
	c := loginSession(t, h, testPassword)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, dashboardRequest(c))
	if rec.Code != 200 {
		t.Fatalf("dashboard = %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"running",
		"full pass: 40 / 400 records (10%), 12 skipped, 3 pages",
		"changes since 2026-10-29T08:00:00-03:00",
		"failed",
		"boom ",
		"cycle 9",
		"running now",
		"rate limited, waited 45s",
		"Agents: 1 mirror hits, 2 live fetches, 3 live searches, 4 errors, 5 rate-limited",
		"Cache: 6 queued, 7 saved, 8 dropped",
		"warning",
		`http-equiv="refresh"`,
		`content="10"`,
		"updated 2026-10-29",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard lacks %q", want)
		}
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Fatal("dashboard emitted raw script markup from the sync error")
	}
	if !strings.Contains(body, "&lt;script&gt;") {
		t.Fatal("dashboard did not escape the sync error text")
	}
	// A failed resource must carry its reason, never a bare label.
	idx := strings.Index(body, "failed")
	if idx < 0 || !strings.Contains(body[idx:], "boom") {
		t.Fatal("failed phase lacks its error reason nearby")
	}
}

func TestDashboardZeroActivity(t *testing.T) {
	now := time.Date(2026, 10, 29, 12, 10, 0, 0, time.UTC)
	h, _ := fixtureWithNow(t, now, sampleAccounts(t))
	c := loginSession(t, h, testPassword)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, dashboardRequest(c))
	if rec.Code != 200 {
		t.Fatalf("dashboard = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "no activity yet") {
		t.Fatal("zero activity should render 'no activity yet'")
	}
}

func TestMetaRefreshOnlyOnDashboard(t *testing.T) {
	h, _ := newFixture(t, emptyAccounts)
	r := httptest.NewRequest("GET", "/admin/login", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if strings.Contains(rec.Body.String(), `http-equiv="refresh"`) {
		t.Fatal("login page must not auto-refresh")
	}
}
