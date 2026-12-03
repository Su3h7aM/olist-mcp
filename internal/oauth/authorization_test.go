package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// leak marks text that no authorization log may repeat.
const leak = "private-marker"

// scriptedStore answers the calls of one authorization.
type scriptedStore struct {
	Store
	consumeErr, credentialsErr, saveErr error
	saves                               int
	identity                            []byte
}

func (s *scriptedStore) ConsumeState(context.Context, []byte, []byte, time.Time) (storage.AuthorizationState, error) {
	if s.consumeErr != nil {
		return storage.AuthorizationState{}, s.consumeErr
	}
	return storage.AuthorizationState{AccountID: "account-id"}, nil
}

func (s *scriptedStore) CredentialsByID(context.Context, string) (storage.Credentials, error) {
	return storage.Credentials{
		Account:  accounts.Account{ID: "account-id", Slug: "empresa_01"},
		ClientID: "fake-client",
		Secret:   fakeClientSecret,
	}, s.credentialsErr
}

func (s *scriptedStore) SaveTokens(_ context.Context, _ string, identity []byte, _ storage.Tokens, _ ...storage.AuthorizationActor) error {
	s.saves++
	s.identity = identity
	return s.saveErr
}

// provider is a fake token endpoint with one answer. Every other path of its
// server refuses the request.
type provider struct {
	url string

	mu    sync.Mutex
	paths []string
}

func newProvider(t *testing.T, status int, body string) *provider {
	p := &provider{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.paths = append(p.paths, r.URL.Path)
		p.mu.Unlock()
		if r.URL.Path != "/token" {
			http.Error(w, leak, http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}

func (p *provider) requests() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.paths)
}

const authorizationTokens = `{"access_token":"private-marker-access","refresh_token":"private-marker-refresh","token_type":"Bearer","expires_in":3600,"refresh_expires_in":7200}`

func complete(t *testing.T, store Store, tokenURL string, q url.Values) (AuthorizationResult, string) {
	t.Helper()
	logs := &logBuffer{}
	m := New(store, Config{TokenURL: tokenURL, RedirectURL: "http://localhost/callback", Logger: slog.New(slog.NewJSONHandler(logs, nil))})
	return m.CompleteAuthorization(testContext(t), q, nil, netip.Addr{}), logs.String()
}

func TestAuthorizationOnlyCallsTheTokenEndpoint(t *testing.T) {
	p := newProvider(t, http.StatusOK, authorizationTokens)
	store := &scriptedStore{}
	result, logs := complete(t, store, p.url+"/token", url.Values{"state": {"fake-state"}, "code": {"fake-code"}})
	if result.Status != http.StatusOK || result.Message != "Account empresa_01 is authorized." || result.Failure != "" {
		t.Fatalf("result = %+v", result)
	}
	if got := p.requests(); !slices.Equal(got, []string{"/token"}) {
		t.Errorf("provider requests = %v, want only the token endpoint", got)
	}
	if store.saves != 1 || store.identity != nil {
		t.Errorf("saves = %d with identity %q, want one without identity", store.saves, store.identity)
	}
	if logs != "" {
		t.Errorf("a successful authorization logged %s", logs)
	}
}

func TestAuthorizationFailuresAreLogged(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	private := errors.New(leak + " database detail")
	valid := url.Values{"state": {leak + "-state"}, "code": {leak + "-code"}}
	with := func(key, value string) url.Values {
		q := url.Values{"state": valid["state"]}
		q.Set(key, value)
		return q
	}
	for _, test := range []struct {
		name  string
		store scriptedStore
		query url.Values
		// status and body are the answer of the token endpoint.
		status   int
		body     string
		tokenURL string
		want     int
		failure  accounts.Failure
		log      map[string]any
	}{
		{name: "no state", query: url.Values{}, want: 400,
			log: map[string]any{"stage": "state", "reason": "missing_or_repeated"}},
		{name: "unknown state", store: scriptedStore{consumeErr: storage.ErrNotFound}, query: valid, want: 400,
			log: map[string]any{"stage": "state", "reason": "not_found"}},
		{name: "state lookup", store: scriptedStore{consumeErr: private}, query: valid, want: 400,
			log: map[string]any{"stage": "state", "reason": "storage_error"}},
		{name: "consent denied", query: with("error", "access_denied"), want: 400, failure: accounts.FailureDenied,
			log: map[string]any{"stage": "provider_error", "reason": "access_denied", "account_id": "account-id"}},
		{name: "unknown provider error", query: with("error", leak), want: 400, failure: accounts.FailureError,
			log: map[string]any{"stage": "provider_error", "reason": "unrecognized_error_code", "account_id": "account-id"}},
		{name: "no code", query: with("other", "x"), want: 400, failure: accounts.FailureError,
			log: map[string]any{"stage": "code", "reason": "missing_or_repeated", "account_id": "account-id"}},
		{name: "credentials", store: scriptedStore{credentialsErr: private}, query: valid, want: 400, failure: accounts.FailureError,
			log: map[string]any{"stage": "credentials", "reason": "storage_error", "account_id": "account-id"}},
		{name: "client rejected", query: valid, status: 401, body: `{"error":"invalid_client","error_description":"private-marker"}`, want: 502, failure: accounts.FailureClient,
			log: map[string]any{"stage": "exchange", "reason": "invalid_client", "http_status": 401.0, "account_id": "account-id"}},
		{name: "unknown token error", query: valid, status: 400, body: `{"error":"private-marker"}`, want: 502, failure: accounts.FailureClient,
			log: map[string]any{"stage": "exchange", "reason": "unrecognized_error_code", "http_status": 400.0, "account_id": "account-id"}},
		{name: "server error", query: valid, status: 500, body: leak, want: 502, failure: accounts.FailureClient,
			log: map[string]any{"stage": "exchange", "reason": "no_error_code", "http_status": 500.0, "account_id": "account-id"}},
		{name: "no access token", query: valid, status: 200, body: `{"refresh_token":"private-marker"}`, want: 502, failure: accounts.FailureClient,
			log: map[string]any{"stage": "exchange", "reason": "unusable_response", "account_id": "account-id"}},
		{name: "token endpoint down", query: valid, tokenURL: closed.URL + "/token", want: 502, failure: accounts.FailureClient,
			log: map[string]any{"stage": "exchange", "reason": "transport_error", "account_id": "account-id"}},
		{name: "no refresh token", query: valid, status: 200, body: `{"access_token":"private-marker","expires_in":60}`, want: 502, failure: accounts.FailureError,
			log: map[string]any{"stage": "token_response", "reason": "incomplete token response", "account_id": "account-id"}},
		{name: "bad lifetime", query: valid, status: 200, body: `{"access_token":"private-marker","refresh_token":"private-marker","expires_in":60,"refresh_expires_in":"private-marker"}`, want: 502, failure: accounts.FailureError,
			log: map[string]any{"stage": "token_response", "reason": "invalid refresh_expires_in in token response", "account_id": "account-id"}},
		{name: "account gone", store: scriptedStore{saveErr: storage.ErrNotFound}, query: valid, status: 200, body: authorizationTokens, want: 500, failure: accounts.FailureError,
			log: map[string]any{"stage": "save_tokens", "reason": "not_found", "account_id": "account-id"}},
		{name: "save", store: scriptedStore{saveErr: private}, query: valid, status: 200, body: authorizationTokens, want: 500, failure: accounts.FailureError,
			log: map[string]any{"stage": "save_tokens", "reason": "storage_error", "account_id": "account-id"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			tokenURL := test.tokenURL
			if tokenURL == "" {
				tokenURL = newProvider(t, test.status, test.body).url + "/token"
			}
			result, logs := complete(t, &test.store, tokenURL, test.query)
			if result.Status != test.want || result.Failure != test.failure {
				t.Errorf("result = %+v, want status %d and failure %q", result, test.want, test.failure)
			}
			var entry map[string]any
			if err := json.Unmarshal([]byte(logs), &entry); err != nil {
				t.Fatalf("want one log line, got %q: %v", logs, err)
			}
			want := maps.Clone(test.log)
			want["level"], want["msg"], want["time"] = "WARN", "account authorization failed", entry["time"]
			if !maps.Equal(entry, want) {
				t.Errorf("log = %v, want %v", entry, want)
			}
			for _, secret := range []string{leak, fakeClientSecret} {
				if strings.Contains(logs, secret) || strings.Contains(result.Message, secret) {
					t.Errorf("%q in the log or the answer: %s %s", secret, logs, result.Message)
				}
			}
		})
	}
}
