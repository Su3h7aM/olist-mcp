//go:build integration

// Package integration tests the gateway as one process against a fake Olist, a
// fake identity provider and PostgreSQL. GATEWAY_TEST_DSN names the database
// server. Each test creates its own database there and drops it.
package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/config"
	"github.com/Su3h7aM/olist-mcp/internal/gateway"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

const (
	metricsToken = "fake-metrics-token-0123456789"
	// privateQuery marks query values. No log of the gateway can hold it.
	privateQuery = "fake-private-query"
	// wait bounds every wait of a test.
	wait = 20 * time.Second
)

// companies are the six accounts.
var companies = []string{"empresa_01", "empresa_02", "empresa_03", "empresa_04", "empresa_05", "empresa_06"}

// logBuffer collects all log output of a test.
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

// entries returns the JSON log lines with the message.
func (l *logBuffer) entries(t *testing.T, message string) []map[string]any {
	t.Helper()
	var found []map[string]any
	for line := range strings.Lines(l.String()) {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("log line is not JSON: %q", line)
		}
		if entry["msg"] == message {
			found = append(found, entry)
		}
	}
	return found
}

// env is the surroundings of a gateway: they stay when the gateway restarts.
type env struct {
	t        *testing.T
	provider *fakeProvider
	olist    *fakeOlist
	logs     *logBuffer
	config   config.Config
	database *pgxpool.Config
	// pool and store are for the test itself, not for the gateway.
	pool         *pgxpool.Pool
	store        *storage.Store
	creds        *admin.Credentials
	serviceToken string
	ids          map[string]string // account ID by company
	// states and tokens are secrets that no log or access_log row can hold.
	states          []string
	tokens          []string
	operatorID      string
	operatorSession string
}

// newEnv prepares a database with the six accounts, not yet authorized. The
// settings replace the defaults of the test.
func newEnv(t *testing.T, settings map[string]string) *env {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	e := &env{t: t, logs: &logBuffer{}, ids: map[string]string{}}
	databaseURL := createMigratedDatabase(t, ctx)
	e.provider = newFakeProvider(t)
	e.olist = newFakeOlist(t, e.provider)

	dir := t.TempDir()
	file := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	key := make([]byte, 32)
	rand.Read(key)
	encodedKey := base64.StdEncoding.EncodeToString(key)
	values := map[string]string{
		"GATEWAY_DATABASE_URL":          databaseURL,
		"GATEWAY_ENCRYPTION_KEYS_FILE":  file("keys", "test:"+encodedKey+"\n"),
		"GATEWAY_METRICS_TOKEN_FILE":    file("metrics", metricsToken+"\n"),
		"GATEWAY_LISTEN_ADDR":           "127.0.0.1:0",
		"GATEWAY_CALLBACK_LISTEN_ADDR":  "127.0.0.1:0",
		"GATEWAY_PUBLIC_URL":            "http://127.0.0.1",
		"GATEWAY_API_URL":               e.olist.url,
		"GATEWAY_AUTHORIZATION_URL":     e.provider.url + "/auth",
		"GATEWAY_TOKEN_URL":             e.provider.url + "/token",
		"GATEWAY_BUDGET_BURST":          strconv.Itoa(ratelimit.OlistShortLimit),
		"GATEWAY_BUDGET_MAX_CONCURRENT": strconv.Itoa(ratelimit.OlistShortLimit),
		"GATEWAY_RETRY_ATTEMPTS":        "3",
		"GATEWAY_RETRY_BASE_DELAY":      "1ms",
		"GATEWAY_RETRY_MAX_DELAY":       "5ms",
		"GATEWAY_REQUEST_TIMEOUT":       "10s",
		"GATEWAY_UPSTREAM_TIMEOUT":      "5s",
	}
	for name, value := range settings {
		values[name] = value
	}
	// No setting of the machine that runs the test can change the gateway.
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "GATEWAY_") && name != "GATEWAY_TEST_DSN" {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, value := range values {
		if value != "" {
			t.Setenv(name, value)
		}
	}
	var err error
	if e.config, err = config.Load(); err != nil {
		t.Fatal(err)
	}
	if e.database, err = pgxpool.ParseConfig(e.config.DatabaseURL); err != nil {
		t.Fatal("invalid test database URL")
	}
	e.pool = e.openPool()
	e.store = storage.New(e.pool, e.config.EncryptionKeys)
	e.creds = admin.NewCredentials(e.store)
	for _, company := range companies {
		a, err := e.store.Add(ctx, company, "Fictional "+company, clientID(company), []byte(clientSecret(company)))
		if err != nil {
			t.Fatal(err)
		}
		e.ids[company] = a.ID
	}
	created, err := e.creds.Create(ctx, admin.Actor{}, "partner")
	if err != nil {
		t.Fatal(err)
	}
	var grants []storage.ModuleGrant
	for _, level := range admin.EveryModule(admin.LevelRead) {
		scope := catalog.ParseScope(level)
		grants = append(grants, storage.ModuleGrant{Module: scope.Module, Level: scope.Capability})
	}
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, created.Credential.ID, companies, grants); err != nil {
		t.Fatal(err)
	}
	// The audit trail of a test starts empty: the setup is not what it checks.
	if _, err := e.pool.Exec(ctx, "DELETE FROM admin_audit"); err != nil {
		t.Fatal(err)
	}
	e.serviceToken = created.Token
	e.tokens = append(e.tokens, created.Token)

	e.captureDefaultLogs()
	// Registered last, so it runs first, after the test and its gateways.
	t.Cleanup(func() { e.assertNoSecretsIn("the log", e.logs.String(), encodedKey) })
	return e
}

// createDatabase creates an empty database for one test and returns the
// URL to connect to it.
func createDatabase(t *testing.T, ctx context.Context, dsn string) string {
	t.Helper()
	if err := startDatabaseRun(dsn); err != nil {
		t.Fatalf("start integration database run: %v", err)
	}
	return databaseRun.Create(t, ctx)
}

func (e *env) openPool() *pgxpool.Pool {
	e.t.Helper()
	pool, err := pgxpool.NewWithConfig(context.Background(), e.database.Copy())
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(pool.Close)
	return pool
}

func (e *env) listenForChange(trigger string) func() {
	t := e.t
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	t.Cleanup(cancel)
	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, stop := context.WithTimeout(context.Background(), wait)
		defer stop()
		if err := conn.Hijack().Close(closeCtx); err != nil {
			t.Error(err)
		}
	})
	if _, err := conn.Exec(ctx, `CREATE FUNCTION test_notify_change() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
  PERFORM pg_notify('gateway_test_change', '');
  RETURN NULL;
 END $$;
 CREATE TRIGGER test_notify_change `+trigger+` EXECUTE FUNCTION test_notify_change();
 LISTEN gateway_test_change`); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if _, err := conn.Conn().WaitForNotification(ctx); err != nil {
			t.Fatalf("wait for database change: %v", err)
		}
	}
}

// captureDefaultLogs sends the output of the default loggers to the log of the
// test, so that the search for secrets also covers it.
func (e *env) captureDefaultLogs() {
	logger, output, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(e.logger())
	e.t.Cleanup(func() {
		slog.SetDefault(logger)
		log.SetOutput(output)
		log.SetFlags(flags)
	})
}

// logger is the logger of the gateway at every level, so that no line escapes
// the search for secrets.
func (e *env) logger() *slog.Logger { return telemetry.NewLogger(e.logs, slog.LevelDebug) }

// assertNoSecretsIn fails the test when text holds a credential or payload data.
func (e *env) assertNoSecretsIn(where, text string, more ...string) {
	e.t.Helper()
	secrets := append(e.provider.knownSecrets(), metricsToken, privateData, privateQuery)
	for _, company := range companies {
		secrets = append(secrets, clientSecret(company))
	}
	secrets = append(secrets, e.states...)
	secrets = append(secrets, e.tokens...)
	secrets = append(secrets, more...)
	for _, secret := range secrets {
		if i := strings.Index(text, secret); i >= 0 {
			line := text[strings.LastIndexByte(text[:i], '\n')+1:]
			line, _, _ = strings.Cut(line, "\n")
			e.t.Errorf("%s holds the secret %q: %s", where, secret, line)
		}
	}
}

// instance is one running gateway.
type instance struct {
	env           *env
	api, callback string // base URLs
	manager       *oauth.Manager
	pool          *pgxpool.Pool
	cancel        context.CancelFunc
	// stopped is closed when Serve returned; err is its result.
	stopped chan struct{}
	err     error
}

// start runs a new gateway with its own database pool. The test stops it at its
// end, if the test did not.
func (e *env) start() *instance {
	e.t.Helper()
	pool := e.openPool()
	store := storage.New(pool, e.config.EncryptionKeys)
	g, err := gateway.New(e.config, gateway.Dependencies{Pool: pool, Store: store, Logger: e.logger()})
	if err != nil {
		e.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	i := &instance{
		env: e, pool: pool, manager: g.Manager(), cancel: cancel, stopped: make(chan struct{}),
		api:      "http://" + g.APIAddr().String(),
		callback: "http://" + g.CallbackAddr().String(),
	}
	go func() {
		defer close(i.stopped)
		i.err = g.Serve(ctx)
	}()
	e.t.Cleanup(i.stop)
	return i
}

// stop stops the gateway and waits for the end, as a signal does.
func (i *instance) stop() {
	i.env.t.Helper()
	i.cancel()
	await(i.env.t, i.stopped)
	if i.err != nil {
		i.env.t.Errorf("the gateway stopped with an error: %v", i.err)
	}
	i.pool.Close()
}

func await[T any](t *testing.T, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(wait):
		t.Fatal("timed out")
		panic("unreachable")
	}
}

func (e *env) operator() (admin.Actor, string) {
	e.t.Helper()
	if e.operatorSession == "" {
		users := admin.NewUsers(e.store)
		const pass = "fake integration passphrase"
		if err := users.Create(context.Background(), "integration_op", []byte(pass)); err != nil {
			e.t.Fatal(err)
		}
		token, err := users.Login(context.Background(), "integration_op", []byte(pass), "", netip.MustParseAddr("127.0.0.1"))
		if err != nil {
			e.t.Fatal(err)
		}
		id, err := users.Authenticate(context.Background(), token)
		if err != nil {
			e.t.Fatal(err)
		}
		e.operatorID, e.operatorSession = id, token
	}
	return admin.Actor{ID: e.operatorID, ClientIP: netip.MustParseAddr("127.0.0.1")}, e.operatorSession
}

// consentURL starts the authorization of an account and returns its state and
// browser nonce cookie header.
func (i *instance) consentURL(company string) (state, cookie string) {
	i.env.t.Helper()
	actor, session := i.env.operator()
	raw, nonce, err := admin.NewAccounts(i.env.store, i.manager).Authorize(context.Background(), actor, session, company)
	if err != nil {
		i.env.t.Fatal(err)
	}
	u, err := url.Parse(raw)
	if err != nil {
		i.env.t.Fatal(err)
	}
	state = u.Query().Get("state")
	i.env.states = append(i.env.states, state)
	return state, "gateway_oauth=" + nonce
}

// authorize does the consent of each company through the callback listener.
func (i *instance) authorize(companies ...string) {
	i.env.t.Helper()
	for _, company := range companies {
		state, cookie := i.consentURL(company)
		query := url.Values{"state": {state}, "code": {i.env.provider.consent(company)}}
		if res := i.send(request{url: i.callback + "/oauth/callback?" + query.Encode(), header: map[string]string{"Cookie": cookie}}); res.status != http.StatusOK {
			i.env.t.Fatalf("authorize %s: %d %s", company, res.status, res.body)
		}
	}
}

// request is one HTTP request of a test.
type request struct {
	ctx    context.Context
	method string
	url    string
	header map[string]string
	body   string
}

type response struct {
	status int
	header http.Header
	body   string
	err    error
}

// client follows no redirect and keeps no connection.
var client = &http.Client{
	Timeout:       wait,
	Transport:     &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// try sends a request. It can run in any goroutine.
func try(r request) response {
	if r.ctx == nil {
		r.ctx = context.Background()
	}
	if r.method == "" {
		r.method = http.MethodGet
	}
	var payload io.Reader
	if r.body != "" {
		payload = strings.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(r.ctx, r.method, r.url, payload)
	if err != nil {
		return response{err: err}
	}
	for name, value := range r.header {
		req.Header.Set(name, value)
	}
	res, err := client.Do(req)
	if err != nil {
		return response{err: err}
	}
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	return response{status: res.StatusCode, header: res.Header, body: string(body), err: err}
}

func (i *instance) send(r request) response {
	i.env.t.Helper()
	res := try(r)
	if res.err != nil {
		i.env.t.Fatal(res.err)
	}
	return res
}

// read is the request of the default partner credential for a route of an account.
func (i *instance) read(company, route string) request {
	return i.readAs(i.env.serviceToken, company, route)
}

func (i *instance) readAs(token, company, route string) request {
	path := i.api + "/v1" + route
	if company != "" {
		separator := "?"
		if strings.Contains(route, "?") {
			separator = "&"
		}
		path += separator + "contas=" + company
	}
	return request{
		url:    path,
		header: map[string]string{"Authorization": "Bearer " + token},
	}
}

func (i *instance) get(company, route string) response {
	i.env.t.Helper()
	return i.send(i.read(company, route))
}

func (i *instance) getAs(token, company, route string) response {
	i.env.t.Helper()
	return i.send(i.readAs(token, company, route))
}

// metrics scrapes the metrics and checks that they hold no secret.
func (i *instance) metrics() string {
	i.env.t.Helper()
	res := i.send(request{url: i.api + "/metrics", header: map[string]string{"Authorization": "Bearer " + metricsToken}})
	if res.status != http.StatusOK {
		i.env.t.Fatalf("metrics: %d", res.status)
	}
	i.env.assertNoSecretsIn("the metrics", res.body)
	return res.body
}

// assertMetrics checks that the scrape has each line.
func (i *instance) assertMetrics(lines ...string) {
	i.env.t.Helper()
	text := "\n" + i.metrics()
	for _, line := range lines {
		if !strings.Contains(text, "\n"+line+"\n") {
			i.env.t.Errorf("the metrics miss %s:%s", line, text)
		}
	}
}

// assertData checks a successful read of the data of one company.
func (e *env) assertData(res response, company, route string) {
	e.t.Helper()
	var body struct {
		Conta, Caminho string
		Itens          []struct{ Conta, Caminho string }
	}
	err := json.Unmarshal([]byte(res.body), &body)
	if len(body.Itens) > 0 {
		body.Conta, body.Caminho = body.Itens[0].Conta, body.Itens[0].Caminho
	}
	if res.status != http.StatusOK || err != nil || body.Conta != company || body.Caminho != route {
		e.t.Errorf("%s %s: response = %d %s", company, route, res.status, res.body)
	}
}

// assertError checks a typed error of the gateway.
func (e *env) assertError(res response, status int, code string) {
	e.t.Helper()
	var body struct{ Error struct{ Code string } }
	if res.status != status || json.Unmarshal([]byte(res.body), &body) != nil || body.Error.Code != code {
		e.t.Errorf("response = %d %s, want %d %s", res.status, res.body, status, code)
	}
}

// status returns the stored status of an account.
func (e *env) status(company string) string {
	e.t.Helper()
	var status string
	if err := e.pool.QueryRow(context.Background(), "SELECT status FROM accounts WHERE slug=$1", company).Scan(&status); err != nil {
		e.t.Fatal(err)
	}
	return status
}

// contains reports whether a database dump holds a value, as text or as the hex
// form of a bytea.
func contains(dump, value string) bool {
	return strings.Contains(dump, value) || strings.Contains(dump, hex.EncodeToString([]byte(value)))
}

func filteredGrant(account, operation string, filters map[string][]string) storage.ModuleGrant {
	op, ok := catalog.ByID(operation)
	if !ok {
		panic("missing fixture operation: " + operation)
	}
	return storage.ModuleGrant{
		AccountSlug:  account,
		Module:       op.Scope().Module,
		Level:        op.Scope().Capability,
		FixedFilters: map[string]map[string][]string{operation: filters},
	}
}
