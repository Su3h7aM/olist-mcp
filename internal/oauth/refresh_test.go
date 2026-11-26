package oauth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/retry"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// answer is one response of the fake token endpoint.
type answer struct {
	// status is the HTTP status.
	status int
	// body is the JSON body.
	body string
}

var serverError = answer{
	status: http.StatusInternalServerError,
	body:   `{"error":"server_error","error_description":"private-detail"}`,
}

func tokenAnswer(access, refresh string) answer {
	extra := ""
	if refresh != "" {
		extra = fmt.Sprintf(`,"refresh_token":%q`, refresh)
	}
	return answer{
		status: http.StatusOK,
		body:   fmt.Sprintf(`{"access_token":%q,"token_type":"Bearer","expires_in":14400,"refresh_expires_in":86400%s}`, access, extra),
	}
}

// fakeProvider is a token endpoint that records the requests of each client.
type fakeProvider struct {
	// server is the HTTP server of the endpoint.
	server *httptest.Server
	// mu guards forms and reply.
	mu sync.Mutex
	// forms holds the form of each request.
	forms []url.Values
	// reply answers the request with the given number, which starts at one.
	reply func(w http.ResponseWriter, r *http.Request, call int, form url.Values)
}

func newFakeProvider(t *testing.T) *fakeProvider {
	p := &fakeProvider{}
	p.answers()
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Error(err)
			return
		}
		p.mu.Lock()
		p.forms = append(p.forms, r.PostForm)
		call, reply := len(p.forms), p.reply
		p.mu.Unlock()
		reply(w, r, call, r.PostForm)
	}))
	t.Cleanup(p.server.Close)
	return p
}

// answers makes the provider send the given responses in order. The last one
// repeats. Without responses, each call rotates the pair.
func (p *fakeProvider) answers(list ...answer) {
	p.handle(func(w http.ResponseWriter, _ *http.Request, call int, _ url.Values) {
		a := tokenAnswer(fmt.Sprintf("access-%d", call), fmt.Sprintf("refresh-%d", call))
		if len(list) > 0 {
			a = list[min(call, len(list))-1]
		}
		a.write(w)
	})
}

func (p *fakeProvider) handle(reply func(w http.ResponseWriter, r *http.Request, call int, form url.Values)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reply = reply
}

func (p *fakeProvider) requests() []url.Values {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.forms)
}

func (p *fakeProvider) calls() int { return len(p.requests()) }

// hold makes the provider wait for release before it rotates the pair.
func (p *fakeProvider) hold(t *testing.T) (release func()) {
	gate := make(chan struct{})
	release = sync.OnceFunc(func() { close(gate) })
	// Cleanups run last in, first out: this one frees the server before Close.
	t.Cleanup(release)
	p.handle(func(w http.ResponseWriter, _ *http.Request, call int, _ url.Values) {
		<-gate
		tokenAnswer(fmt.Sprintf("access-%d", call), fmt.Sprintf("refresh-%d", call)).write(w)
	})
	return release
}

func (a answer) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(a.status)
	fmt.Fprint(w, a.body)
}

type fixture struct {
	// pool is a direct connection to the test database.
	pool *pgxpool.Pool
	// store is the store of the first instance.
	store *storage.Store
	// provider is the fake token endpoint.
	provider *fakeProvider
	// clock is the clock of the managers.
	clock *fakeClock
	// logs collects the log output of the managers.
	logs *logBuffer
	// account is the account under test.
	account accounts.Account
	// clientID is the OAuth client ID of the account.
	clientID string
}

// newFixture creates an active account with the pair "access-0" and
// "refresh-0". Its access token has expired.
func newFixture(t *testing.T) *fixture {
	pool, store := testStore(t)
	f := &fixture{
		pool:     pool,
		store:    store,
		provider: newFakeProvider(t),
		clock:    newFakeClock(),
		logs:     &logBuffer{},
	}
	f.account, f.clientID = addAccount(t, pool, store)
	f.save(t, f.account.ID, f.pair("access-0", "refresh-0", -time.Minute))
	return f
}

func (f *fixture) pair(access, refresh string, accessLifetime time.Duration) storage.Tokens {
	expiry := f.clock.Now().Add(24 * time.Hour)
	return storage.Tokens{
		Access:        access,
		Refresh:       refresh,
		AccessExpiry:  f.clock.Now().Add(accessLifetime),
		RefreshExpiry: &expiry,
		ObtainedAt:    f.clock.Now(),
	}
}

func (f *fixture) save(t *testing.T, accountID string, tokens storage.Tokens) {
	t.Helper()
	if err := f.store.SaveTokens(testContext(t), accountID, []byte("11111111111"), tokens); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) config() Config {
	return Config{
		TokenURL: f.provider.server.URL,
		Refresh: RefreshConfig{
			AccessMargin:   5 * time.Minute,
			DeadlineMargin: 2 * time.Hour,
			Interval:       10 * time.Millisecond,
			Retry: retry.Policy{
				Attempts:  3,
				BaseDelay: time.Millisecond,
				MaxDelay:  2 * time.Millisecond,
			},
		},
		Clock:  f.clock,
		Logger: slog.New(slog.NewTextHandler(f.logs, nil)),
	}
}

func (f *fixture) manager() *Manager { return New(f.store, f.config()) }

func (f *fixture) state(t *testing.T, accountID string) storage.TokenState {
	t.Helper()
	state, err := f.store.TokenState(testContext(t), accountID)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// assertStored checks the status, the pair and the version of the account.
func (f *fixture) assertStored(t *testing.T, status accounts.Status, access, refresh string, version int64) {
	t.Helper()
	got := f.state(t, f.account.ID)
	if got.Status != status || got.Access != access || got.Refresh != refresh || got.Version != version {
		t.Errorf("stored = %s %s %s version %d, want %s %s %s version %d", got.Status, got.Access, got.Refresh, got.Version, status, access, refresh, version)
	}
}

// assertNoSecrets checks that neither the logs nor the errors quote a secret or
// text of the provider.
func (f *fixture) assertNoSecrets(t *testing.T, errs ...error) {
	t.Helper()
	text := f.logs.String()
	for _, err := range errs {
		if err != nil {
			text += err.Error()
		}
	}
	for _, secret := range []string{fakeClientSecret, "access-", "refresh-", "private-detail"} {
		if strings.Contains(text, secret) {
			t.Errorf("%q in the logs or errors: %s", secret, text)
		}
	}
}

// waiters counts the callers that wait for a refresh of the manager.
func waiters(m *Manager) int {
	m.flights.mu.Lock()
	defer m.flights.mu.Unlock()
	total := 0
	for _, f := range m.flights.flights {
		total += f.waiters
	}
	return total
}

// lockWaiters counts the transactions that wait for an account lock.
func (f *fixture) lockWaiters(t *testing.T) int {
	t.Helper()
	var count int
	if err := f.pool.QueryRow(testContext(t), "SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND objsubid=2 AND NOT granted AND database=(SELECT oid FROM pg_database WHERE datname=current_database())").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

type tokenResult struct {
	// token is the returned access token.
	token string
	// err is the returned error.
	err error
}

func tokenAsync(ctx context.Context, m *Manager, accountID string) <-chan tokenResult {
	result := make(chan tokenResult, 1)
	go func() {
		token, err := m.Token(ctx, accountID)
		result <- tokenResult{
			token: token,
			err:   err,
		}
	}()
	return result
}

func expectToken(t *testing.T, result <-chan tokenResult, want string) {
	t.Helper()
	select {
	case got := <-result:
		if got.err != nil || got.token != want {
			t.Errorf("Token = %q, %v, want %q", got.token, got.err, want)
		}
	case <-time.After(testTimeout):
		t.Fatal("Token did not return")
	}
}

func TestTokenRefreshesWithinTheMarginPostgres(t *testing.T) {
	f := newFixture(t)
	f.save(t, f.account.ID, f.pair("access-0", "refresh-0", time.Hour))
	m, ctx := f.manager(), testContext(t)
	f.clock.Advance(55*time.Minute - time.Second)
	if got, err := m.Token(ctx, f.account.ID); err != nil || got != "access-0" || f.provider.calls() != 0 {
		t.Fatalf("before the margin: %q, %v, %d calls", got, err, f.provider.calls())
	}
	f.clock.Advance(time.Second)
	for range 2 {
		if got, err := m.Token(ctx, f.account.ID); err != nil || got != "access-1" {
			t.Fatalf("within the margin: %q, %v", got, err)
		}
	}
	if f.provider.calls() != 1 {
		t.Errorf("token requests = %d, want 1", f.provider.calls())
	}
}

func TestShortLivedTokenIsUsedPostgres(t *testing.T) {
	f := newFixture(t)
	f.provider.answers(answer{
		status: http.StatusOK,
		body:   `{"access_token":"access-1","refresh_token":"refresh-1","expires_in":60}`,
	})
	if got, err := f.manager().Token(testContext(t), f.account.ID); err != nil || got != "access-1" || f.provider.calls() != 1 {
		t.Fatalf("Token = %q, %v, %d calls", got, err, f.provider.calls())
	}
}

func TestConcurrentCallersRefreshOncePostgres(t *testing.T) {
	f := newFixture(t)
	release := f.provider.hold(t)
	m, ctx := f.manager(), testContext(t)
	const callers = 40
	results := make([]<-chan tokenResult, callers)
	for i := range results {
		results[i] = tokenAsync(ctx, m, f.account.ID)
	}
	waitFor(t, "all callers to share the refresh", func() bool { return waiters(m) == callers })
	release()
	for _, result := range results {
		expectToken(t, result, "access-1")
	}
	if f.provider.calls() != 1 {
		t.Errorf("token requests = %d, want 1", f.provider.calls())
	}
	f.assertStored(t, accounts.StatusActive, "access-1", "refresh-1", 2)
}

func TestTwoInstancesRefreshOncePostgres(t *testing.T) {
	f := newFixture(t)
	release := f.provider.hold(t)
	_, otherStore := testStore(t)
	ctx := testContext(t)
	first := tokenAsync(ctx, f.manager(), f.account.ID)
	waitFor(t, "the first request", func() bool { return f.provider.calls() == 1 })
	second := tokenAsync(ctx, New(otherStore, f.config()), f.account.ID)
	waitFor(t, "the second instance to wait for the lock", func() bool { return f.lockWaiters(t) == 1 })
	release()
	expectToken(t, first, "access-1")
	expectToken(t, second, "access-1")
	if f.provider.calls() != 1 {
		t.Errorf("token requests = %d, want 1", f.provider.calls())
	}
	f.assertStored(t, accounts.StatusActive, "access-1", "refresh-1", 2)
}

func TestAuthorizationWaitsForARefreshPostgres(t *testing.T) {
	f := newFixture(t)
	release := f.provider.hold(t)
	ctx := testContext(t)
	refreshed := tokenAsync(ctx, f.manager(), f.account.ID)
	waitFor(t, "the request", func() bool { return f.provider.calls() == 1 })
	saved := make(chan error, 1)
	consent := f.pair("consent-access", "consent-refresh", time.Hour)
	go func() { saved <- f.store.SaveTokens(ctx, f.account.ID, []byte("11111111111"), consent) }()
	waitFor(t, "the consent to wait for the lock", func() bool { return f.lockWaiters(t) == 1 })
	release()
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
	if got := <-refreshed; got.err != nil {
		t.Fatal(got.err)
	}
	// The newer consent wins: the refresh cannot overwrite it.
	f.assertStored(t, accounts.StatusActive, "consent-access", "consent-refresh", 3)
}

func TestRefreshStoresThePairPostgres(t *testing.T) {
	for name, test := range map[string]struct {
		body            string
		refresh         string
		refreshLifetime time.Duration
	}{
		"rotation": {
			body:            `{"access_token":"access-1","refresh_token":"refresh-1","expires_in":14400,"refresh_expires_in":86400}`,
			refresh:         "refresh-1",
			refreshLifetime: 24 * time.Hour,
		},
		"no rotation": {
			body:            `{"access_token":"access-1","expires_in":14400,"refresh_expires_in":2592000}`,
			refresh:         "refresh-0",
			refreshLifetime: 30 * 24 * time.Hour,
		},
		"no refresh expiry": {
			body:    `{"access_token":"access-1","refresh_token":"refresh-1","expires_in":14400}`,
			refresh: "refresh-1",
		},
		"refresh token without expiry": {
			body:    `{"access_token":"access-1","refresh_token":"refresh-1","expires_in":14400,"refresh_expires_in":0}`,
			refresh: "refresh-1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.provider.answers(answer{
				status: http.StatusOK,
				body:   test.body,
			})
			f.clock.Advance(time.Minute)
			if got, err := f.manager().Token(testContext(t), f.account.ID); err != nil || got != "access-1" {
				t.Fatalf("Token = %q, %v", got, err)
			}
			f.assertStored(t, accounts.StatusActive, "access-1", test.refresh, 2)
			state, now := f.state(t, f.account.ID), f.clock.Now()
			if !state.ObtainedAt.Equal(now) || !state.AccessExpiry.Equal(now.Add(4*time.Hour)) {
				t.Errorf("obtained %s, access expiry %s", state.ObtainedAt, state.AccessExpiry)
			}
			switch {
			case test.refreshLifetime == 0 && state.RefreshExpiry != nil:
				t.Errorf("refresh expiry = %s, want none", state.RefreshExpiry)
			case test.refreshLifetime != 0 && (state.RefreshExpiry == nil || !state.RefreshExpiry.Equal(now.Add(test.refreshLifetime))):
				t.Errorf("refresh expiry = %v, want after %s", state.RefreshExpiry, test.refreshLifetime)
			}
			want := url.Values{
				"grant_type":    {"refresh_token"},
				"refresh_token": {"refresh-0"},
				"client_id":     {f.clientID},
				"client_secret": {fakeClientSecret},
			}
			if got := f.provider.requests(); len(got) != 1 || got[0].Encode() != want.Encode() {
				t.Errorf("token requests = %v", got)
			}
		})
	}
}

func TestRejectedRefreshRequiresAuthorizationPostgres(t *testing.T) {
	for _, code := range []string{"invalid_grant", "invalid_client", "unauthorized_client"} {
		t.Run(code, func(t *testing.T) {
			f := newFixture(t)
			f.provider.answers(answer{
				status: http.StatusBadRequest,
				body:   fmt.Sprintf(`{"error":%q,"error_description":"private-detail"}`, code),
			})
			m, ctx := f.manager(), testContext(t)
			_, first := m.Token(ctx, f.account.ID)
			_, second := m.Token(ctx, f.account.ID)
			if !errors.Is(first, ErrReauthorizationRequired) || !errors.Is(second, ErrReauthorizationRequired) {
				t.Errorf("errors = %v, %v", first, second)
			}
			if f.provider.calls() != 1 {
				t.Errorf("token requests = %d, want 1", f.provider.calls())
			}
			f.assertStored(t, accounts.StatusReauthorizationRequired, "access-0", "refresh-0", 1)
			if logs := f.logs.String(); !strings.Contains(logs, "needs a new authorization") || !strings.Contains(logs, f.account.Slug) {
				t.Errorf("logs = %s", logs)
			}
			f.assertNoSecrets(t, first, second)
		})
	}
}

func TestUncertainResultIsRetriedPostgres(t *testing.T) {
	good := tokenAnswer("access-9", "refresh-9")
	for name, fail := range map[string]func(w http.ResponseWriter, r *http.Request){
		"server error": func(w http.ResponseWriter, _ *http.Request) { serverError.write(w) },
		"unusable response": func(w http.ResponseWriter, _ *http.Request) {
			incomplete := answer{
				status: http.StatusOK,
				body:   `{"access_token":"access-bad"}`,
			}
			incomplete.write(w)
		},
		"closed connection": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		"timeout":           func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.provider.handle(func(w http.ResponseWriter, r *http.Request, call int, _ url.Values) {
				if call < 3 {
					fail(w, r)
					return
				}
				good.write(w)
			})
			config := f.config()
			var delays []time.Duration
			config.Jitter = func(d time.Duration) time.Duration {
				delays = append(delays, d)
				return 0
			}
			m := New(f.store, config)
			m.client.Timeout = 200 * time.Millisecond
			if got, err := m.Token(testContext(t), f.account.ID); err != nil || got != "access-9" {
				t.Fatalf("Token = %q, %v", got, err)
			}
			for i, form := range f.provider.requests() {
				if form.Get("refresh_token") != "refresh-0" {
					t.Errorf("request %d used another refresh token", i+1)
				}
			}
			want := []time.Duration{config.Refresh.Retry.BaseDelay / 2, config.Refresh.Retry.MaxDelay / 2}
			if f.provider.calls() != 3 || !slices.Equal(delays, want) {
				t.Errorf("token requests = %d, jitter bounds = %v", f.provider.calls(), delays)
			}
		})
	}
}

func TestUncertainResultKeepsTheAccountPostgres(t *testing.T) {
	for name, test := range map[string]struct {
		reply answer
		calls int
	}{
		"server error": {
			reply: serverError,
			calls: 3,
		},
		"limit": {
			reply: answer{
				status: http.StatusTooManyRequests,
				body:   `{"error":"private-detail"}`,
			},
			calls: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.provider.answers(test.reply)
			m, ctx := f.manager(), testContext(t)
			_, err := m.Token(ctx, f.account.ID)
			if !errors.Is(err, ErrRefreshUnavailable) {
				t.Errorf("error = %v", err)
			}
			if f.provider.calls() != test.calls {
				t.Errorf("token requests = %d, want %d", f.provider.calls(), test.calls)
			}
			f.assertStored(t, accounts.StatusActive, "access-0", "refresh-0", 1)
			if logs := f.logs.String(); !strings.Contains(logs, "token refresh failed") {
				t.Errorf("logs = %s", logs)
			}
			f.assertNoSecrets(t, err)
			f.provider.answers()
			if _, err := m.Token(ctx, f.account.ID); err != nil {
				t.Errorf("a later call failed: %v", err)
			}
		})
	}
}

func TestExpiredRefreshTokenIsNotSentPostgres(t *testing.T) {
	f := newFixture(t)
	f.clock.Advance(24 * time.Hour)
	if _, err := f.manager().Token(testContext(t), f.account.ID); !errors.Is(err, ErrReauthorizationRequired) {
		t.Errorf("error = %v", err)
	}
	if f.provider.calls() != 0 {
		t.Errorf("token requests = %d, want 0", f.provider.calls())
	}
	f.assertStored(t, accounts.StatusReauthorizationRequired, "access-0", "refresh-0", 1)
}

func TestInactiveAccountIsNotRefreshedPostgres(t *testing.T) {
	f := newFixture(t)
	m, ctx := f.manager(), testContext(t)
	pending, _ := addAccount(t, f.pool, f.store)
	if _, err := m.Token(ctx, pending.ID); !errors.Is(err, ErrNotAuthorized) {
		t.Errorf("pending account: %v", err)
	}
	if err := f.store.Disable(ctx, f.account.Slug); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Token(ctx, f.account.ID); !errors.Is(err, ErrNotAuthorized) {
		t.Errorf("disabled account: %v", err)
	}
	if err := m.Rejected(ctx, f.account.ID, "access-0"); !errors.Is(err, ErrNotAuthorized) {
		t.Errorf("rejected token of a disabled account: %v", err)
	}
	if f.provider.calls() != 0 {
		t.Errorf("token requests = %d, want 0", f.provider.calls())
	}
}

var errCommit = errors.New("fictional commit failure")

// commitFailure is a store whose token updates fail at the commit.
type commitFailure struct {
	Store
	// committed makes the update succeed before it reports the failure.
	committed bool
	// markError is the failure of the write that follows, if any.
	markError error
}

func (s commitFailure) UpdateTokens(ctx context.Context, accountID string, update func(storage.TokenState) (storage.TokenChange, error)) error {
	if s.committed {
		if err := s.Store.UpdateTokens(ctx, accountID, update); err != nil {
			return err
		}
		return errCommit
	}
	return s.Store.UpdateTokens(ctx, accountID, func(current storage.TokenState) (storage.TokenChange, error) {
		change, err := update(current)
		if err == nil {
			err = errCommit
		}
		return change, err
	})
}

func (s commitFailure) RequireReauthorization(ctx context.Context, ref storage.TokenRef) (bool, error) {
	if s.markError != nil {
		return false, s.markError
	}
	return s.Store.RequireReauthorization(ctx, ref)
}

func TestCommitFailurePostgres(t *testing.T) {
	errMark := errors.New("fictional status failure")
	for name, test := range map[string]struct {
		store   commitFailure
		want    []error
		status  accounts.Status
		access  string
		refresh string
		version int64
	}{
		"database reachable": {
			want:    []error{ErrReauthorizationRequired},
			status:  accounts.StatusReauthorizationRequired,
			access:  "access-0",
			refresh: "refresh-0",
			version: 1,
		},
		"database not reachable": {
			store: commitFailure{
				markError: errMark,
			},
			want:    []error{errCommit, errMark},
			status:  accounts.StatusActive,
			access:  "access-0",
			refresh: "refresh-0",
			version: 1,
		},
		"commit happened": {
			store: commitFailure{
				committed: true,
			},
			want:    []error{errCommit},
			status:  accounts.StatusActive,
			access:  "access-1",
			refresh: "refresh-1",
			version: 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			store := test.store
			store.Store = f.store
			_, err := New(store, f.config()).Token(testContext(t), f.account.ID)
			for _, want := range test.want {
				if !errors.Is(err, want) {
					t.Errorf("error = %v, want %v", err, want)
				}
			}
			if f.provider.calls() != 1 {
				t.Errorf("token requests = %d, want 1", f.provider.calls())
			}
			f.assertStored(t, test.status, test.access, test.refresh, test.version)
			f.assertNoSecrets(t, err)
		})
	}
}

func TestLostTransactionRequiresAuthorizationPostgres(t *testing.T) {
	f := newFixture(t)
	ctx := testContext(t)
	f.provider.handle(func(w http.ResponseWriter, _ *http.Request, _ int, _ url.Values) {
		// End the connection that holds the account lock, as a database restart does.
		var ended bool
		if err := f.pool.QueryRow(ctx, "SELECT pg_terminate_backend(pid, 5000) FROM pg_locks WHERE locktype='advisory' AND objsubid=2 AND granted AND database=(SELECT oid FROM pg_database WHERE datname=current_database())").Scan(&ended); err != nil || !ended {
			t.Error("cannot end the transaction", err)
		}
		tokenAnswer("access-1", "refresh-1").write(w)
	})
	_, err := f.manager().Token(ctx, f.account.ID)
	if !errors.Is(err, ErrReauthorizationRequired) {
		t.Errorf("error = %v", err)
	}
	f.assertStored(t, accounts.StatusReauthorizationRequired, "access-0", "refresh-0", 1)
	f.assertNoSecrets(t, err)
}

func TestRejectedTokenPostgres(t *testing.T) {
	f := newFixture(t)
	f.save(t, f.account.ID, f.pair("access-0", "refresh-0", time.Hour))
	m, ctx := f.manager(), testContext(t)
	if err := m.Rejected(ctx, f.account.ID, "access-old"); err != nil || f.provider.calls() != 0 {
		t.Fatalf("old token: %v, %d calls", err, f.provider.calls())
	}
	release := f.provider.hold(t)
	const callers = 20
	results := make(chan error, callers)
	for range callers {
		go func() { results <- m.Rejected(ctx, f.account.ID, "access-0") }()
	}
	waitFor(t, "all callers to share the refresh", func() bool { return waiters(m) == callers })
	release()
	for range callers {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if err := m.Rejected(ctx, f.account.ID, "access-0"); err != nil {
		t.Error(err)
	}
	if got, err := m.Token(ctx, f.account.ID); err != nil || got != "access-1" || f.provider.calls() != 1 {
		t.Errorf("Token = %q, %v, %d calls", got, err, f.provider.calls())
	}
}

func TestCanceledCallerKeepsTheNewPairPostgres(t *testing.T) {
	f := newFixture(t)
	release := f.provider.hold(t)
	m := f.manager()
	ctx, cancel := context.WithCancel(testContext(t))
	result := tokenAsync(ctx, m, f.account.ID)
	waitFor(t, "the request", func() bool { return f.provider.calls() == 1 })
	cancel()
	if got := <-result; !errors.Is(got.err, context.Canceled) {
		t.Fatalf("error = %v", got.err)
	}
	release()
	waitFor(t, "the pair to be stored", func() bool { return f.state(t, f.account.ID).Version == 2 })
	f.assertStored(t, accounts.StatusActive, "access-1", "refresh-1", 2)
}

func TestCanceledCallerDoesNotStopTheOthersPostgres(t *testing.T) {
	f := newFixture(t)
	release := f.provider.hold(t)
	m := f.manager()
	canceled, cancel := context.WithCancel(testContext(t))
	first := tokenAsync(canceled, m, f.account.ID)
	waitFor(t, "the request", func() bool { return f.provider.calls() == 1 })
	second := tokenAsync(testContext(t), m, f.account.ID)
	waitFor(t, "both callers", func() bool { return waiters(m) == 2 })
	cancel()
	if got := <-first; !errors.Is(got.err, context.Canceled) {
		t.Fatalf("error = %v", got.err)
	}
	release()
	expectToken(t, second, "access-1")
}

func TestCancellationStopsTheRetriesPostgres(t *testing.T) {
	f := newFixture(t)
	f.provider.answers(serverError)
	config := f.config()
	config.Refresh.Retry.BaseDelay = time.Hour
	config.Refresh.Retry.MaxDelay = time.Hour
	m := New(f.store, config)
	ctx, cancel := context.WithCancel(testContext(t))
	result := tokenAsync(ctx, m, f.account.ID)
	waitFor(t, "the request", func() bool { return f.provider.calls() == 1 })
	cancel()
	if got := <-result; !errors.Is(got.err, context.Canceled) {
		t.Fatalf("error = %v", got.err)
	}
	// The abandoned refresh records its failure and ends without another request.
	waitFor(t, "the failure record", func() bool { return strings.Contains(f.logs.String(), "token refresh failed") })
	if f.provider.calls() != 1 {
		t.Errorf("token requests = %d, want 1", f.provider.calls())
	}
	f.assertStored(t, accounts.StatusActive, "access-0", "refresh-0", 1)
}

func TestRefreshLoopPostgres(t *testing.T) {
	f := newFixture(t)
	// add creates an idle account with a valid access token.
	add := func(access string, obtainedAgo time.Duration, expiresIn *time.Duration) (accounts.Account, string) {
		account, clientID := addAccount(t, f.pool, f.store)
		tokens := f.pair(access, "refresh-"+access, 4*time.Hour)
		tokens.ObtainedAt = f.clock.Now().Add(-obtainedAgo)
		tokens.RefreshExpiry = nil
		if expiresIn != nil {
			expiry := f.clock.Now().Add(*expiresIn)
			tokens.RefreshExpiry = &expiry
		}
		f.save(t, account.ID, tokens)
		return account, clientID
	}
	hour, day := time.Hour, 24*time.Hour
	// The failing account is the oldest one, so each pass starts with it.
	failing, failingClient := add("failing", 23*hour+30*time.Minute, nil)
	byAge, _ := add("by-age", 23*hour, nil)
	byExpiry, _ := add("by-expiry", time.Minute, &hour)
	expired, expiredClient := add("expired", 2*hour, new(-time.Minute))
	young, youngClient := add("young", 21*hour, nil)
	longLived, longLivedClient := add("long-lived", 23*hour, &day)
	f.save(t, f.account.ID, f.pair("access-0", "refresh-0", time.Hour))
	f.provider.handle(func(w http.ResponseWriter, _ *http.Request, call int, form url.Values) {
		if form.Get("client_id") == failingClient {
			serverError.write(w)
			return
		}
		tokenAnswer("new", fmt.Sprintf("refresh-%d", call)).write(w)
	})
	ctx, cancel := context.WithCancel(testContext(t))
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.manager().RunRefreshLoop(ctx)
	}()
	requestsOf := func(clientID string) (count int) {
		for _, form := range f.provider.requests() {
			if form.Get("client_id") == clientID {
				count++
			}
		}
		return count
	}
	// A second round of attempts shows that a later pass tries again.
	waitFor(t, "two passes", func() bool { return requestsOf(failingClient) >= 6 })
	cancel()
	select {
	case <-done:
	case <-time.After(testTimeout):
		t.Fatal("the loop did not stop")
	}
	for name, test := range map[string]struct {
		account accounts.Account
		status  accounts.Status
		version int64
	}{
		"failing":    {failing, accounts.StatusActive, 1},
		"by age":     {byAge, accounts.StatusActive, 2},
		"by expiry":  {byExpiry, accounts.StatusActive, 2},
		"expired":    {expired, accounts.StatusReauthorizationRequired, 1},
		"young":      {young, accounts.StatusActive, 1},
		"long lived": {longLived, accounts.StatusActive, 1},
	} {
		got := f.state(t, test.account.ID)
		if got.Status != test.status || got.Version != test.version {
			t.Errorf("%s: %s version %d, want %s version %d", name, got.Status, got.Version, test.status, test.version)
		}
	}
	for _, clientID := range []string{expiredClient, youngClient, longLivedClient, f.clientID} {
		if requestsOf(clientID) != 0 {
			t.Errorf("%s: unexpected token request", clientID)
		}
	}
	if logs := f.logs.String(); !strings.Contains(logs, failing.Slug) {
		t.Errorf("logs = %s", logs)
	}
	f.assertNoSecrets(t)
}

func TestUnexpiredTokenSurvivesUnavailableRefreshPostgres(t *testing.T) {
	f := newFixture(t)
	f.save(t, f.account.ID, f.pair("access-valid", "refresh-valid", time.Minute))
	f.provider.answers(serverError)
	got, err := f.manager().Token(testContext(t), f.account.ID)
	if err != nil || got != "access-valid" {
		t.Fatalf("Token = %q, %v", got, err)
	}
}
