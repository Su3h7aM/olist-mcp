package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

// defaultTestCredential grants all catalog GET JSON operations on the test
// accounts, so existing proxy tests exercise routing, retries and budgets.
var defaultTestCredential = func() *policy.Credential {
	ops := make(map[string]policy.ModuleGrant)
	for _, op := range catalog.Operations() {
		if op.Method == http.MethodGet && op.JSON {
			ops[op.Scope().Module] = policy.ModuleGrant{Level: op.Scope().Capability}
		}
	}
	return &policy.Credential{
		ID:          "test-cred",
		Name:        "test",
		TokenPrefix: "olgw_test1234",
		Accounts: map[string]map[string]policy.ModuleGrant{
			"empresa_01": ops,
			"empresa_02": ops,
			"empresa_03": ops,
			"empresa_04": ops,
		},
	}
}()

// tokenPrefix is the start of every fake token. No response and no log of the
// gateway can contain it.
const tokenPrefix = "fake-access-token-"

const ordersURL = "/v1/pedidos?contas=empresa_01"
const orderURL = "/v1/pedidos/7?contas=empresa_01"

type fakeAccounts struct{ err error }

func (f fakeAccounts) BySlug(_ context.Context, slug string) (accounts.Account, error) {
	if f.err != nil {
		return accounts.Account{}, f.err
	}
	for i, status := range []accounts.Status{
		accounts.StatusActive,
		accounts.StatusPendingAuthorization,
		accounts.StatusReauthorizationRequired,
		accounts.StatusDisabled,
	} {
		if slug == fmt.Sprintf("empresa_%02d", i+1) {
			return accounts.Account{ID: "id-" + slug, Slug: slug, Status: status}, nil
		}
	}
	return accounts.Account{}, fmt.Errorf("slug %s: %w", slug, ErrAccountNotFound)
}

// fakeTokens gives a new token after each rejection.
type fakeTokens struct {
	tokenErr    error
	rejectedErr error

	mu       sync.Mutex
	rejected []string
	calls    int
}

func (f *fakeTokens) Token(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.tokenErr != nil {
		return "", f.tokenErr
	}
	return fmt.Sprint(tokenPrefix, len(f.rejected)+1), nil
}

func (f *fakeTokens) Rejected(_ context.Context, _, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rejected = append(f.rejected, token)
	return f.rejectedErr
}

// reply is one answer of the fake upstream.
type reply struct {
	status  int
	body    string
	headers []string // name and value pairs
	err     error    // transport failure instead of a response
	hang    bool     // answer only when the request context ends
}

// upstream is a fake Olist transport. It gives its replies in order and repeats
// the last one.
type upstream struct {
	mu       sync.Mutex
	replies  []reply
	requests []*http.Request
}

func (u *upstream) RoundTrip(r *http.Request) (*http.Response, error) {
	u.mu.Lock()
	next := u.replies[min(len(u.requests), len(u.replies)-1)]
	u.requests = append(u.requests, r)
	u.mu.Unlock()
	switch {
	case next.hang:
		<-r.Context().Done()
		return nil, r.Context().Err()
	case next.err != nil:
		return nil, next.err
	}
	header := make(http.Header)
	for i := 0; i < len(next.headers); i += 2 {
		header.Add(next.headers[i], next.headers[i+1])
	}
	return &http.Response{
		StatusCode: next.status,
		Header:     header,
		Body:       io.NopCloser(strings.NewReader(next.body)),
		Request:    r,
	}, nil
}

func (u *upstream) calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.requests)
}

// harness is a handler on fakes. Change the fields, then call handler.
type harness struct {
	upstream *upstream
	tokens   *fakeTokens
	accounts fakeAccounts
	client   olist.Config
	budget   ratelimit.Config
	options  Options
}

func newHarness(replies ...reply) *harness {
	if len(replies) == 0 {
		replies = []reply{{status: http.StatusOK, body: `{"itens":[]}`}}
	}
	fake := &upstream{replies: replies}
	return &harness{
		upstream: fake,
		tokens:   &fakeTokens{},
		client: olist.Config{
			BaseURL:          "https://olist.test/public-api/v3",
			Timeout:          5 * time.Second,
			MaxResponseBytes: 1 << 10,
			Transport:        fake,
		},
		budget: ratelimit.Config{
			DefaultPercent: 100, Burst: 4, MaxConcurrent: 4, MaxBlock: 2 * time.Minute,
		},
		options: Options{
			Retry:   RetryPolicy{Attempts: 3, BaseDelay: time.Second, MaxDelay: 10 * time.Second},
			Timeout: time.Minute,
			Jitter:  func(time.Duration) time.Duration { return 0 },
		},
	}
}

// complete returns the options with all dependencies. Call it in the synctest
// bubble of the test.
func (h *harness) complete(t *testing.T) Options {
	t.Helper()
	client, err := olist.New(h.client)
	if err != nil {
		t.Fatalf("olist.New: %v", err)
	}
	budgets, err := ratelimit.NewRegistry(h.budget)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	options := h.options
	options.Client, options.Budgets = client, budgets
	options.Accounts, options.Tokens = h.accounts, h.tokens
	return options
}

func (h *harness) handler(t *testing.T) http.Handler {
	t.Helper()
	handler, err := New(h.complete(t))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return handler
}

// serve calls the handler and checks that the response holds no token.
func serve(t *testing.T, h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	if _, ok := CredentialFromContext(r.Context()); !ok {
		r = r.WithContext(WithCredential(r.Context(), defaultTestCredential))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if dump := fmt.Sprint(w.Header()) + w.Body.String(); strings.Contains(dump, tokenPrefix) {
		t.Errorf("the response holds a token: %s", dump)
	}
	return w
}

func get(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	return serve(t, h, httptest.NewRequest(http.MethodGet, target, nil))
}

// assertError checks the status and the code of a typed error.
func assertError(t *testing.T, w *httptest.ResponseRecorder, want failure) {
	t.Helper()
	var body struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("status %d, body %q: %v", w.Code, w.Body, err)
	}
	if w.Code != want.status || body.Error.Code != want.code || body.Error.Message == "" {
		t.Errorf("response = %d %+v, want %d %s", w.Code, body.Error, want.status, want.code)
	}
	if got := w.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
}

// sentTokens returns the bearer token of each upstream request.
func (u *upstream) sentTokens() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	tokens := make([]string, len(u.requests))
	for i, r := range u.requests {
		tokens[i] = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	return tokens
}
