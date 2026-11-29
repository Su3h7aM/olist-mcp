package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	serviceToken = "olgw_1234567890abcdef1234567890abcdef"
	scrapeToken  = "fake-metrics-token"
	privateText  = "fake-private-text"
)

type fakeAuthenticator struct {
	hash [sha256.Size]byte
	cred *policy.Credential
	err  error
}

func (f fakeAuthenticator) Authenticate(_ context.Context, tokenHash [sha256.Size]byte) (*policy.Credential, error) {
	if f.err != nil {
		return nil, f.err
	}
	if subtle.ConstantTimeCompare(tokenHash[:], f.hash[:]) != 1 {
		return nil, ErrCredentialNotFound
	}
	return f.cred, nil
}

// logBuffer collects the JSON log of a test.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// lines returns the log lines with the message.
func (l *logBuffer) lines(t *testing.T, message string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for line := range strings.Lines(l.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		if entry["msg"] == message {
			found = append(found, entry)
		}
	}
	return found
}

type fixture struct {
	logs     *logBuffer
	logger   *slog.Logger
	metrics  *telemetry.Registry
	observer *Observer
	api      API
	// seen are the headers of each request that reached the proxy.
	seen []http.Header
}

func bearer(t *testing.T, token string) *Bearer {
	t.Helper()
	b, err := NewBearer(token)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{logs: &logBuffer{}, metrics: telemetry.NewRegistry()}
	f.logger = slog.New(slog.NewJSONHandler(f.logs, nil))
	f.observer = NewObserver(f.logger, f.metrics)
	f.api = API{
		Proxy: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.seen = append(f.seen, r.Header.Clone())
			w.WriteHeader(http.StatusBadGateway)
			Report(r.Context(), proxy.Report{
				Account: "empresa_01", Route: "/pedidos/{idPedido}", Status: http.StatusBadGateway,
				Code: "upstream_unavailable", Attempts: 3, Cause: errors.New(privateText),
			})
		}),
		Credentials: fakeAuthenticator{
			hash: policy.HashToken(serviceToken),
			cred: &policy.Credential{
				ID:          "cred-1",
				Name:        "partner",
				TokenPrefix: policy.ExtractTokenPrefix(serviceToken),
			},
		},
		Scrape:  bearer(t, scrapeToken),
		Metrics: f.metrics,
		Ready:   func(context.Context) error { return nil },
	}
	return f
}

func (f *fixture) handler(t *testing.T) http.Handler {
	t.Helper()
	h, err := NewAPI(f.observer, f.api)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func send(h http.Handler, method, target string, authorization ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	for _, value := range authorization {
		r.Header.Add("Authorization", value)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct{ Error struct{ Code string } }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}
	return body.Error.Code
}

const ordersURL = "/v1/pedidos/7?cliente=" + privateText

func TestServiceAuthentication(t *testing.T) {
	for name, authorization := range map[string][]string{
		"missing":       nil,
		"empty":         {""},
		"wrong":         {"Bearer fake-wrong-token"},
		"prefix":        {"Bearer " + serviceToken[:len(serviceToken)-1]},
		"longer":        {"Bearer " + serviceToken + "x"},
		"no scheme":     {serviceToken},
		"other scheme":  {"Basic " + serviceToken},
		"two spaces":    {"Bearer  " + serviceToken},
		"metrics token": {"Bearer " + scrapeToken},
		"two headers":   {"Bearer " + serviceToken, "Bearer " + serviceToken},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			w := send(f.handler(t), http.MethodGet, ordersURL, authorization...)
			if w.Code != http.StatusUnauthorized || errorCode(t, w) != "unauthorized" {
				t.Errorf("response = %d %s", w.Code, w.Body)
			}
			if len(f.seen) != 0 {
				t.Error("the request reached the proxy")
			}
			lines := f.logs.lines(t, "request")
			if len(lines) != 1 || lines[0]["code"] != "unauthorized" || lines[0]["level"] != "WARN" {
				t.Errorf("log = %v", lines)
			}
			if logs := f.logs.String(); strings.Contains(logs, "fake-") {
				t.Errorf("the log holds request data: %s", logs)
			}
		})
	}
}

func TestServiceCredentialDoesNotReachTheProxy(t *testing.T) {
	for _, scheme := range []string{"Bearer ", "bearer "} {
		f := newFixture(t)
		send(f.handler(t), http.MethodGet, ordersURL, scheme+serviceToken)
		if len(f.seen) != 1 || f.seen[0].Values("Authorization") != nil {
			t.Errorf("%q: headers at the proxy = %v", scheme, f.seen)
		}
	}
}

func TestNewBearerRejects(t *testing.T) {
	for _, token := range []string{"", " ", "a b", "a\n", "a\x00", "segredo-ç"} {
		if _, err := NewBearer(token); err == nil {
			t.Errorf("NewBearer accepted %q", token)
		}
	}
}

func TestRequestLogAndMetrics(t *testing.T) {
	f := newFixture(t)
	h := f.handler(t)
	w := send(h, http.MethodGet, ordersURL, "Bearer "+serviceToken)

	lines := f.logs.lines(t, "request")
	if len(lines) != 1 {
		t.Fatalf("log = %v", lines)
	}
	line := lines[0]
	for key, want := range map[string]any{
		"level": "WARN", "route": "/pedidos/{idPedido}", "account": "empresa_01", "credential": "partner",
		"status": float64(502), "attempts": float64(3), "code": "upstream_unavailable",
		"cause": "type *errors.errorString", "request_id": w.Header().Get("X-Request-Id"),
	} {
		if line[key] != want {
			t.Errorf("%s = %v, want %v", key, line[key], want)
		}
	}
	if _, ok := line["duration_ms"].(float64); !ok || w.Header().Get("X-Request-Id") == "" {
		t.Errorf("duration or request ID is missing: %v", line)
	}
	for _, secret := range []string{privateText, serviceToken, "/pedidos/7"} {
		if strings.Contains(f.logs.String(), secret) {
			t.Errorf("the log holds %q: %s", secret, f.logs)
		}
	}

	scrape := send(h, http.MethodGet, "/metrics", "Bearer "+scrapeToken)
	for _, want := range []string{
		`gateway_requests_total{route="/pedidos/{idPedido}",account="empresa_01",credential="partner",status="502",code="upstream_unavailable"} 1`,
		`gateway_request_duration_seconds_count{route="/pedidos/{idPedido}"} 1`,
		`gateway_upstream_attempts_total{account="empresa_01"} 3`,
	} {
		if !strings.Contains(scrape.Body.String(), want+"\n") {
			t.Errorf("metrics miss %s:\n%s", want, scrape.Body)
		}
	}
}

func TestMetricsNeedTheirToken(t *testing.T) {
	f := newFixture(t)
	h := f.handler(t)
	for name, authorization := range map[string][]string{"none": nil, "service": {"Bearer " + serviceToken}} {
		w := send(h, http.MethodGet, "/metrics", authorization...)
		if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "gateway_") {
			t.Errorf("%s: response = %d %s", name, w.Code, w.Body)
		}
	}
	f = newFixture(t)
	f.api.Scrape = nil
	if w := send(f.handler(t), http.MethodGet, "/metrics", "Bearer "+scrapeToken); w.Code != http.StatusNotFound {
		t.Errorf("without a metrics token: status = %d, want 404", w.Code)
	}
}

func TestHealthAndReadiness(t *testing.T) {
	f := newFixture(t)
	var down error
	f.api.Ready = func(ctx context.Context) error {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the check has no deadline")
		}
		return down
	}
	h := f.handler(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		if w := send(h, http.MethodGet, path); w.Code != http.StatusOK || w.Body.String() != "{\"status\":\"ok\"}\n" {
			t.Errorf("%s = %d %q", path, w.Code, w.Body)
		}
	}
	if logs := f.logs.String(); logs != "" {
		t.Errorf("successful probes are in the log: %s", logs)
	}

	down = errors.New(privateText)
	if w := send(h, http.MethodGet, "/readyz"); w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), privateText) {
		t.Errorf("readiness = %d %q", w.Code, w.Body)
	}
	if w := send(h, http.MethodGet, "/healthz"); w.Code != http.StatusOK {
		t.Errorf("liveness depends on the database: %d", w.Code)
	}
	lines := f.logs.lines(t, "request")
	if len(lines) != 1 || lines[0]["route"] != "/readyz" || lines[0]["cause"] != "type *errors.errorString" {
		t.Errorf("log = %v", lines)
	}
}

func TestOtherRoutes(t *testing.T) {
	h := newFixture(t).handler(t)
	for _, target := range []string{"/", "/oauth/callback", "/v1", "/v2/pedidos", "//healthz", "/healthz/", "/x/../healthz"} {
		if w := send(h, http.MethodGet, target, "Bearer "+serviceToken); w.Code != http.StatusNotFound || errorCode(t, w) != "route_not_allowed" {
			t.Errorf("GET %s = %d %s, want 404 route_not_allowed", target, w.Code, w.Body)
		}
	}
	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		if w := send(h, http.MethodPost, path, "Bearer "+scrapeToken); w.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s = %d, want 405", path, w.Code)
		}
		if w := send(h, http.MethodHead, path, "Bearer "+scrapeToken); w.Code != http.StatusOK {
			t.Errorf("HEAD %s = %d, want 200", path, w.Code)
		}
	}
	// Other methods get the authentication and then the typed error of the proxy.
	if w := send(h, http.MethodPost, ordersURL); w.Code != http.StatusUnauthorized {
		t.Errorf("POST without a token = %d", w.Code)
	}
}

func TestCredentialResponsesAreNotStored(t *testing.T) {
	f := newFixture(t)
	f.api.MCP = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	h := f.handler(t)
	for _, route := range []struct{ method, path string }{{http.MethodGet, ordersURL}, {http.MethodGet, "/v1"}, {http.MethodGet, mcpPath}, {http.MethodPost, mcpPath}} {
		w := send(h, route.method, route.path, "Bearer "+serviceToken)
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s %s: Cache-Control = %q", route.method, route.path, got)
		}
	}
}

// An unclean path must reach the proxy as it is. A redirect to the cleaned path
// could lead a client from one account to another.
func TestNoRedirectOfUncleanPaths(t *testing.T) {
	for _, target := range []string{
		"/v1/produtos/../pedidos",
		"/v1/pedidos/../../pedidos",
		"/v1//pedidos",
		"/v1/./pedidos",
	} {
		f := newFixture(t)
		var paths []string
		f.api.Proxy = http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { paths = append(paths, r.URL.Path) })
		w := send(f.handler(t), http.MethodGet, target, "Bearer "+serviceToken)
		if w.Header().Get("Location") != "" || !slices.Equal(paths, []string{target}) {
			t.Errorf("%s: status = %d, location = %q, proxy paths = %v", target, w.Code, w.Header().Get("Location"), paths)
		}
	}
}

func TestCallbackServesItsPathOnly(t *testing.T) {
	f := newFixture(t)
	calls := 0
	h := NewCallback(f.observer, "/oauth/callback", http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	if w := send(h, http.MethodGet, "/oauth/callback?code="+privateText+"&state="+privateText); w.Code != http.StatusOK || calls != 1 {
		t.Errorf("callback = %d, calls = %d", w.Code, calls)
	}
	for _, target := range []string{"/", "/healthz", "/readyz", "/metrics", ordersURL} {
		if w := send(h, http.MethodGet, target, "Bearer "+serviceToken); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, w.Code)
		}
	}
	lines := f.logs.lines(t, "request")
	if len(lines) != 1 || lines[0]["route"] != "oauth_callback" || lines[0]["status"] != float64(200) {
		t.Errorf("log = %v", lines)
	}
	if strings.Contains(f.logs.String(), privateText) {
		t.Errorf("the log holds the query: %s", f.logs)
	}
}

func TestWebDashboardObservedAndPanicRedacted(t *testing.T) {
	f := newFixture(t)
	h := NewWeb(f.observer, "/oauth/callback",
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }),
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/boom" {
				panic(errors.New(privateText))
			}
			w.WriteHeader(http.StatusOK)
		}),
	)

	req := httptest.NewRequest(http.MethodPost, "/login?token="+privateText, strings.NewReader("password="+privateText))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || w.Header().Get("X-Request-Id") == "" {
		t.Fatalf("dashboard request = %d, reqID = %q", w.Code, w.Header().Get("X-Request-Id"))
	}

	boom := send(h, http.MethodGet, "/boom?secret="+privateText)
	if boom.Code != http.StatusInternalServerError {
		t.Fatalf("panicking dashboard = %d, want 500", boom.Code)
	}
	if strings.Contains(boom.Body.String(), privateText) {
		t.Errorf("panic response leaked private text: %s", boom.Body)
	}

	requests := f.logs.lines(t, "request")
	panics := f.logs.lines(t, "panic")
	if len(requests) != 2 || len(panics) != 1 {
		t.Fatalf("logs: requests=%d panics=%d", len(requests), len(panics))
	}
	if requests[0]["route"] != "dashboard" || requests[1]["route"] != "dashboard" || requests[1]["status"] != float64(500) {
		t.Errorf("dashboard request logs = %v", requests)
	}
	if panics[0]["request_id"] != requests[1]["request_id"] {
		t.Errorf("panic request_id mismatch: %v vs %v", panics[0], requests[1])
	}
	if strings.Contains(f.logs.String(), privateText) {
		t.Errorf("dashboard logs leaked query, form or panic text: %s", f.logs)
	}

	scrape := httptest.NewRecorder()
	f.metrics.ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, want := range []string{
		`gateway_requests_total{route="dashboard",account="",credential="",status="200",code=""} 1`,
		`gateway_requests_total{route="dashboard",account="",credential="",status="500",code="internal_error"} 1`,
		`gateway_request_duration_seconds_count{route="dashboard"} 2`,
	} {
		if !strings.Contains(scrape.Body.String(), want+"\n") {
			t.Errorf("metrics miss %s:\n%s", want, scrape.Body)
		}
	}
}

func TestPanicIsRecovered(t *testing.T) {
	for name, value := range map[string]any{"error": errors.New(privateText), "text": privateText} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.api.Proxy = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(value) })
			w := send(f.handler(t), http.MethodGet, ordersURL, "Bearer "+serviceToken)
			if w.Code != http.StatusInternalServerError || errorCode(t, w) != "internal_error" {
				t.Errorf("response = %d %s", w.Code, w.Body)
			}
			panics, requests := f.logs.lines(t, "panic"), f.logs.lines(t, "request")
			if len(panics) != 1 || len(requests) != 1 || panics[0]["request_id"] != requests[0]["request_id"] || requests[0]["status"] != float64(500) {
				t.Errorf("log = %v %v", panics, requests)
			}
			if strings.Contains(f.logs.String(), privateText) {
				t.Errorf("the log holds the panic value: %s", f.logs)
			}
		})
	}
}

func TestPanicAfterTheAnswerStartedCutsTheConnection(t *testing.T) {
	f := newFixture(t)
	f.api.Proxy = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, "{\"itens\":[")
		http.NewResponseController(w).Flush()
		panic(privateText)
	})
	s := httptest.NewServer(f.handler(t))
	defer s.Close()
	r, err := http.NewRequest(http.MethodGet, s.URL+ordersURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+serviceToken)
	res, err := s.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, err := io.ReadAll(res.Body); err == nil {
		t.Errorf("the partial body %q looks complete", body)
	}
	s.Close() // waits for the handler, which writes the log
	if len(f.logs.lines(t, "panic")) != 1 || len(f.logs.lines(t, "request")) != 1 || strings.Contains(f.logs.String(), privateText) {
		t.Errorf("log = %s", f.logs)
	}
}

func TestAbortHandlerPassesThrough(t *testing.T) {
	f := newFixture(t)
	f.api.Proxy = http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) })
	h := f.handler(t)
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Error("the abort did not reach the server")
		}
	}()
	send(h, http.MethodGet, ordersURL, "Bearer "+serviceToken)
}

func TestNewAPIRejects(t *testing.T) {
	for name, change := range map[string]func(*API){
		"no proxy":       func(a *API) { a.Proxy = nil },
		"no credentials": func(a *API) { a.Credentials = nil },
		"no check":       func(a *API) { a.Ready = nil },
		"no metrics":     func(a *API) { a.Metrics = nil },
	} {
		f := newFixture(t)
		change(&f.api)
		if _, err := NewAPI(f.observer, f.api); err == nil {
			t.Errorf("%s: NewAPI accepted the parts", name)
		}
	}
}

func TestAccountMetrics(t *testing.T) {
	f := newFixture(t)
	var failure error
	f.metrics.Register(AccountMetrics(f.logger,
		func(context.Context) ([]accounts.Account, error) {
			return []accounts.Account{
				{ID: "id-1", Slug: "empresa_01", Name: privateText, Status: accounts.StatusActive},
				{ID: "id-2", Slug: "empresa_02", Status: accounts.StatusReauthorizationRequired},
			}, failure
		},
		func(id string) ratelimit.Stats {
			if id != "id-1" {
				return ratelimit.Stats{}
			}
			return ratelimit.Stats{Waits: 2, WaitTime: 1500e6, LimitHits: 4}
		}))

	text := func() []string {
		w := httptest.NewRecorder()
		f.metrics.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		body, _ := io.ReadAll(w.Body)
		if strings.Contains(string(body), privateText) {
			t.Error("the metrics hold an account name")
		}
		return strings.Split(string(body), "\n")
	}
	lines := text()
	for _, want := range []string{
		"gateway_account_scrape_success 1",
		`gateway_account_state{account="empresa_01",state="active"} 1`,
		`gateway_account_state{account="empresa_01",state="disabled"} 0`,
		`gateway_account_state{account="empresa_02",state="reauthorization_required"} 1`,
		`gateway_account_state{account="empresa_02",state="active"} 0`,
		`gateway_upstream_limit_responses_total{account="empresa_01"} 4`,
		`gateway_budget_waits_total{account="empresa_01"} 2`,
		`gateway_budget_wait_seconds_total{account="empresa_01"} 1.5`,
		`gateway_budget_waits_total{account="empresa_02"} 0`,
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("metrics miss %s:\n%s", want, strings.Join(lines, "\n"))
		}
	}

	failure = errors.New(privateText)
	lines = text()
	if !slices.Contains(lines, "gateway_account_scrape_success 0") || strings.Contains(strings.Join(lines, "\n"), "gateway_account_state") {
		t.Errorf("metrics after a failure:\n%s", strings.Join(lines, "\n"))
	}
	if strings.Contains(f.logs.String(), privateText) {
		t.Errorf("the log holds the error text: %s", f.logs)
	}
}
