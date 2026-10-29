package adminpage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestDashboardShowsTheConnectionState covers the question the page has to
// answer at a glance: does Olist have a token for this account. The button says
// what pressing it does, and a connected account can still be reconnected, since
// a revoked token looks connected until a sync finds out.
func TestDashboardShowsTheConnectionState(t *testing.T) {
	accounts := func(context.Context) ([]Account, error) {
		return []Account{
			{ID: "account-a", DisplayName: "Connected one", Connected: true},
			{ID: "account-b", DisplayName: "Fresh one", Connected: false},
		}, nil
	}
	h, _ := newFixture(t, accounts)
	c := loginSession(t, h, testPassword)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, dashboardRequest(c))
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard = %d", rec.Code)
	}
	body := rec.Body.String()

	connected := cell(t, body, "account-a")
	if !strings.Contains(connected, "<p>Connected</p>") || !strings.Contains(connected, ">Reconnect</button>") {
		t.Fatalf("connected account row = %q", connected)
	}
	fresh := cell(t, body, "account-b")
	if !strings.Contains(fresh, "<p>Not connected</p>") || !strings.Contains(fresh, ">Connect</button>") {
		t.Fatalf("unconnected account row = %q", fresh)
	}
	// The form still carries only the account and the CSRF token.
	if strings.Count(body, `action="/admin/connect"`) != 2 {
		t.Fatalf("expected one connect form per account, got %d", strings.Count(body, `action="/admin/connect"`))
	}
}

// cell returns the connect form of one account, from its hidden account field to
// the end of that form.
func cell(t *testing.T, body, account string) string {
	t.Helper()
	marker := `name="account" value="` + account + `"`
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatalf("no connect form for %q", account)
	}
	start := strings.LastIndex(body[:i], "<td>")
	end := strings.Index(body[i:], "</td>")
	if start < 0 || end < 0 {
		t.Fatalf("malformed cell for %q", account)
	}
	return body[start : i+end]
}
