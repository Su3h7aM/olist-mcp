package adminpage

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/su3h7am/olist-mcp/internal/owner"
)

type approveCall struct {
	requestID string
	owner     string
	accounts  []string
}

// fakeApprover records decisions and replays canned redirect values.
type fakeApprover struct {
	code        string
	redirect    string
	state       string
	approveErr  error
	redirectErr error
	denyErr     error

	approvals []approveCall
	denials   []string
}

func (f *fakeApprover) Approve(_ context.Context, requestID, owner string, accounts []string) (string, error) {
	if f.approveErr != nil {
		return "", f.approveErr
	}
	f.approvals = append(f.approvals, approveCall{requestID: requestID, owner: owner, accounts: append([]string(nil), accounts...)})
	return f.code, nil
}

func (f *fakeApprover) Deny(_ context.Context, requestID string) error {
	if f.denyErr != nil {
		return f.denyErr
	}
	f.denials = append(f.denials, requestID)
	return nil
}

func (f *fakeApprover) Redirect(_ context.Context, _ string) (string, string, error) {
	if f.redirectErr != nil {
		return "", "", f.redirectErr
	}
	return f.redirect, f.state, nil
}

func consentAccountsFixture() func(context.Context) ([]Account, error) {
	return func(context.Context) ([]Account, error) {
		return []Account{
			{ID: "account-a", DisplayName: "First account"},
			{ID: "account-b", DisplayName: "Second account"},
		}, nil
	}
}

func newConsentFixture(t *testing.T, approver Approver, accounts func(context.Context) ([]Account, error)) (*Handler, *ConsentHandler, *owner.Manager) {
	t.Helper()
	mgr, err := owner.New(owner.Config{PasswordHash: makeTestHash(t, testPassword), PublicOrigin: testOrigin})
	if err != nil {
		t.Fatal(err)
	}
	main, err := New(Config{Owner: mgr, Connect: testConnectHandler(t, mgr), Accounts: accounts})
	if err != nil {
		t.Fatal(err)
	}
	consent, err := NewConsent(ConsentConfig{Owner: mgr, Approver: approver, Accounts: accounts})
	if err != nil {
		t.Fatal(err)
	}
	return main, consent, mgr
}

// consentPost builds an authenticated consent POST with the session CSRF token.
func consentPost(t *testing.T, mgr *owner.Manager, c *http.Cookie, form url.Values) *http.Request {
	t.Helper()
	if _, ok := form["csrf_token"]; !ok {
		form.Set("csrf_token", csrfFor(t, mgr, c))
	}
	r := httptest.NewRequest(http.MethodPost, "/admin/consent", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", testOrigin)
	r.AddCookie(c)
	return r
}

func TestNewConsentRequiresDeps(t *testing.T) {
	mgr, err := owner.New(owner.Config{PasswordHash: makeTestHash(t, testPassword), PublicOrigin: testOrigin})
	if err != nil {
		t.Fatal(err)
	}
	full := ConsentConfig{Owner: mgr, Approver: &fakeApprover{}, Accounts: emptyAccounts}
	if _, err := NewConsent(full); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	bad := []ConsentConfig{
		{Approver: &fakeApprover{}, Accounts: emptyAccounts},
		{Owner: mgr, Accounts: emptyAccounts},
		{Owner: mgr, Approver: &fakeApprover{}},
	}
	for i, c := range bad {
		if _, err := NewConsent(c); err == nil {
			t.Fatalf("config %d accepted without a required field", i)
		}
	}
}

func TestConsentUnauthenticatedRedirects(t *testing.T) {
	_, consent, _ := newConsentFixture(t, &fakeApprover{}, emptyAccounts)
	r := httptest.NewRequest(http.MethodGet, "/admin/consent?id=abc123", nil)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("returned %d, want 303", rec.Code)
	}
	want := "/admin/login?next=" + url.QueryEscape("/admin/consent?id=abc123")
	if loc := rec.Header().Get("Location"); loc != want {
		t.Fatalf("redirected to %q, want %q", loc, want)
	}
	checkSecurityHeaders(t, rec.Header())
}

func TestConsentInvalidIDs(t *testing.T) {
	main, consent, _ := newConsentFixture(t, &fakeApprover{}, emptyAccounts)
	c := loginSession(t, main, testPassword)
	ids := map[string]string{
		"empty":      "",
		"space":      "a b",
		"slash":      "a/b",
		"query":      "a?b",
		"dot":        "a.b",
		"unicode":    "caf\u00e9",
		"too long":   strings.Repeat("a", 129),
		"path steal": "../secret",
	}
	for name, id := range ids {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/admin/consent?id="+url.QueryEscape(id), nil)
			r.AddCookie(c)
			rec := httptest.NewRecorder()
			consent.ServeHTTP(rec, r)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("returned %d, want 400", rec.Code)
			}
			if id != "" && strings.Contains(rec.Body.String(), id) && id != "../secret" {
				t.Fatal("error response echoed the request id")
			}
			checkSecurityHeaders(t, rec.Header())
		})
	}
	// A 128-character id of safe alphabet is accepted (page renders or fails
	// only on accounts, not validation).
	okID := strings.Repeat("a", 128)
	r := httptest.NewRequest(http.MethodGet, "/admin/consent?id="+okID, nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("128-char id returned %d, want 200", rec.Code)
	}
}

func TestConsentPageListsAccounts(t *testing.T) {
	main, consent, mgr := newConsentFixture(t, &fakeApprover{}, consentAccountsFixture())
	c := loginSession(t, main, testPassword)
	r := httptest.NewRequest(http.MethodGet, "/admin/consent?id=req-1_2", nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("returned %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`<form method="post" action="/admin/consent">`,
		`<input type="hidden" name="id" value="req-1_2">`,
		`name="account" value="account-a"`,
		`name="account" value="account-b"`,
		"First account",
		"Second account",
		`name="scope" value="olist:write"`,
		`name="action" value="approve"`,
		`name="action" value="deny"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("consent page lacks %q", want)
		}
	}
	if !strings.Contains(body, "olist:read") || !strings.Contains(body, "checked disabled") {
		t.Fatal("read scope must be shown checked and disabled")
	}
	token := csrfFor(t, mgr, c)
	if !strings.Contains(body, `name="csrf_token" value="`+token+`"`) {
		t.Fatal("consent form lacks the session CSRF token")
	}
	if strings.Contains(strings.ToLower(body), "<script") {
		t.Fatal("consent page contains script markup")
	}
	checkSecurityHeaders(t, rec.Header())
}

func TestConsentApproveSubset(t *testing.T) {
	fake := &fakeApprover{code: "auth-code-123", redirect: "https://client.example/cb?existing=1", state: "client-state-xyz"}
	main, consent, mgr := newConsentFixture(t, fake, consentAccountsFixture())
	c := loginSession(t, main, testPassword)
	form := url.Values{"id": {"req-subset"}, "action": {"approve"}, "account": {"account-b"}}
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, consentPost(t, mgr, c, form))
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("returned %d, want 303", rec.Code)
	}
	if len(fake.approvals) != 1 {
		t.Fatalf("Approve called %d times, want 1", len(fake.approvals))
	}
	call := fake.approvals[0]
	if call.requestID != "req-subset" || call.owner != "owner" {
		t.Fatalf("Approve got id %q owner %q", call.requestID, call.owner)
	}
	if len(call.accounts) != 1 || call.accounts[0] != "account-b" {
		t.Fatalf("Approve got accounts %q, want exactly [account-b]", call.accounts)
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if loc.Scheme != "https" || loc.Host != "client.example" || loc.Path != "/cb" {
		t.Fatalf("redirect went to %q", rec.Header().Get("Location"))
	}
	q := loc.Query()
	if q.Get("code") != "auth-code-123" || q.Get("state") != "client-state-xyz" || q.Get("existing") != "1" {
		t.Fatalf("redirect query = %q, want code, state and the existing parameter", loc.RawQuery)
	}
	checkSecurityHeaders(t, rec.Header())
}

func TestConsentApproveUnknownAccount(t *testing.T) {
	fake := &fakeApprover{code: "code", redirect: "https://client.example/cb", state: "s"}
	main, consent, mgr := newConsentFixture(t, fake, consentAccountsFixture())
	c := loginSession(t, main, testPassword)
	for _, form := range []url.Values{
		{"id": {"req-evil"}, "action": {"approve"}, "account": {"account-a", "no-such-account"}},
		{"id": {"req-none"}, "action": {"approve"}},
		{"id": {"req-bad"}, "action": {"launch"}},
	} {
		rec := httptest.NewRecorder()
		consent.ServeHTTP(rec, consentPost(t, mgr, c, form))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("form %v returned %d, want 400", form, rec.Code)
		}
		checkSecurityHeaders(t, rec.Header())
	}
	if len(fake.approvals) != 0 {
		t.Fatal("Approve was called for an invalid request")
	}
}

func TestConsentDeny(t *testing.T) {
	fake := &fakeApprover{}
	main, consent, mgr := newConsentFixture(t, fake, consentAccountsFixture())
	c := loginSession(t, main, testPassword)
	form := url.Values{"id": {"req-deny"}, "action": {"deny"}}
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, consentPost(t, mgr, c, form))
	if rec.Code != http.StatusOK {
		t.Fatalf("returned %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Access denied") {
		t.Fatal("deny did not render the fixed denied page")
	}
	if len(fake.denials) != 1 || fake.denials[0] != "req-deny" {
		t.Fatalf("Deny calls = %q, want [req-deny]", fake.denials)
	}
	if len(fake.approvals) != 0 {
		t.Fatal("deny called Approve")
	}
	checkSecurityHeaders(t, rec.Header())
}

func TestConsentPostWithoutCSRFRefused(t *testing.T) {
	fake := &fakeApprover{code: "code", redirect: "https://client.example/cb", state: "s"}
	main, consent, _ := newConsentFixture(t, fake, consentAccountsFixture())
	c := loginSession(t, main, testPassword)
	form := url.Values{"id": {"req-nocsrf"}, "action": {"deny"}}
	r := httptest.NewRequest(http.MethodPost, "/admin/consent", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", testOrigin)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if rec.Code == http.StatusSeeOther || rec.Code == http.StatusFound {
		t.Fatal("CSRF-less POST was redirected as if accepted")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("returned %d, want 401", rec.Code)
	}
	if len(fake.denials) != 0 || len(fake.approvals) != 0 {
		t.Fatal("CSRF-less POST reached the approver")
	}
	checkSecurityHeaders(t, rec.Header())
}

func TestConsentApproverErrorsAreFixed(t *testing.T) {
	secret := "approver-internal-failure-7d2c"
	requestID := "req-9f3a"
	cases := map[string]*fakeApprover{
		"approve":  {approveErr: fmt.Errorf("backend %s blew up", secret), code: "c", redirect: "https://client.example/cb", state: "s"},
		"redirect": {redirectErr: fmt.Errorf("lookup %s blew up", secret), code: "c"},
		"deny":     {denyErr: fmt.Errorf("store %s blew up", secret)},
	}
	for name, fake := range cases {
		t.Run(name, func(t *testing.T) {
			main, consent, mgr := newConsentFixture(t, fake, consentAccountsFixture())
			c := loginSession(t, main, testPassword)
			action := name
			if name == "redirect" {
				action = "approve"
			}
			form := url.Values{"id": {requestID}, "action": {action}, "account": {"account-a"}}
			rec := httptest.NewRecorder()
			consent.ServeHTTP(rec, consentPost(t, mgr, c, form))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("returned %d, want 400", rec.Code)
			}
			body := rec.Body.String()
			if strings.Contains(body, secret) {
				t.Fatal("error response leaked the approver error")
			}
			if strings.Contains(body, requestID) {
				t.Fatal("error response echoed the request id")
			}
			if !strings.Contains(body, "could not be processed") {
				t.Fatal("error response lacks the fixed message")
			}
			checkSecurityHeaders(t, rec.Header())
		})
	}
}

func TestConsentMethodAndPath(t *testing.T) {
	main, consent, _ := newConsentFixture(t, &fakeApprover{}, emptyAccounts)
	c := loginSession(t, main, testPassword)
	r := httptest.NewRequest(http.MethodDelete, "/admin/consent?id=x", nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("returned %d, want 405", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != "GET, POST" {
		t.Fatalf("Allow = %q, want GET, POST", got)
	}
	checkSecurityHeaders(t, rec.Header())

	r = httptest.NewRequest(http.MethodGet, "/admin/consent/extra", nil)
	r.AddCookie(c)
	rec = httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("subpath returned %d, want 404", rec.Code)
	}
	checkSecurityHeaders(t, rec.Header())
}

func TestConsentAccountsErrorRendersInline(t *testing.T) {
	boom := &fakeApprover{}
	main, consent, mgr := newConsentFixture(t, boom, func(context.Context) ([]Account, error) {
		return nil, fmt.Errorf("coverage store exploded")
	})
	c := loginSession(t, main, testPassword)
	_ = mgr
	r := httptest.NewRequest(http.MethodGet, "/admin/consent?id=req-1", nil)
	r.AddCookie(c)
	rec := httptest.NewRecorder()
	consent.ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("returned %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "could not be processed") {
		t.Fatal("accounts failure lacks the fixed inline message")
	}
	if strings.Contains(body, "exploded") {
		t.Fatal("page leaked the accounts error")
	}
	if strings.Contains(body, `name="account"`) {
		t.Fatal("page rendered account checkboxes without accounts")
	}
	checkSecurityHeaders(t, rec.Header())
}
