package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/config"
	"github.com/su3h7am/olist-mcp/internal/olistauth"
	"github.com/su3h7am/olist-mcp/internal/owner"
	"golang.org/x/crypto/argon2"
)

// Secrets are compared with strings.Contains and never printed.
const (
	secretA       = "client-secret-A-7731"
	secretB       = "client-secret-B-2208"
	ownerPassword = "owner passphrase for runtime tests"
	publicOrigin  = "https://olist.example.com"
)

// fakeProvider is the OAuth token endpoint. It exchanges known codes and refresh
// tokens, and it checks the client secret sent in the form.
type fakeProvider struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls int
	// seenSecrets records which client IDs presented a matching secret.
	seenClients []string
}

var providerCodes = map[string]struct{ access, refresh string }{
	"code-a": {"tok-a-1", "refresh-a-1"},
	"code-b": {"tok-b-1", "refresh-b-1"},
}

var providerSecrets = map[string]string{"client-a": secretA, "client-b": secretB}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	p := &fakeProvider{}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.calls++
		p.mu.Unlock()
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		clientID := r.PostForm.Get("client_id")
		if providerSecrets[clientID] == "" || r.PostForm.Get("client_secret") != providerSecrets[clientID] {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
		p.mu.Lock()
		p.seenClients = append(p.seenClients, clientID)
		p.mu.Unlock()
		if r.PostForm.Get("grant_type") != "authorization_code" {
			http.Error(w, `{"error":"unsupported_grant_type"}`, http.StatusBadRequest)
			return
		}
		tok, ok := providerCodes[r.PostForm.Get("code")]
		if !ok {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":%q,"token_type":"Bearer","expires_in":14400}`, tok.access, tok.refresh)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakeProvider) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// olistReq is one request the fake Olist API received.
type olistReq struct {
	path  string
	token string
}

// fakeOlist serves the Olist API. Each access token maps to an account label,
// and the records it returns carry that label so tests can detect leakage.
type fakeOlist struct {
	srv       *httptest.Server
	mu        sync.Mutex
	reqs      []olistReq
	owners    map[string]string // access token -> account label
	counts    map[string]int    // account label -> number of products, contacts and orders
	quota     bool              // when set, responses carry X-RateLimit headers
	failChild string
}

func newFakeOlist(t *testing.T, counts map[string]int) *fakeOlist {
	t.Helper()
	f := &fakeOlist{
		owners: map[string]string{"tok-a-1": "a", "tok-b-1": "b"},
		counts: counts,
	}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		token := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
		f.mu.Lock()
		f.reqs = append(f.reqs, olistReq{path: request.URL.Path, token: token})
		label, ok := f.owners[token]
		n := f.counts[label]
		served := len(f.reqs)
		quota := f.quota
		failChild := f.failChild
		f.mu.Unlock()
		if !ok {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if failChild != "" && strings.HasSuffix(request.URL.Path, failChild) {
			http.Error(w, "child failure", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if quota {
			remaining := 60 - served
			if remaining < 0 {
				remaining = 0
			}
			w.Header().Set("X-RateLimit-Limit", "60")
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
			w.Header().Set("X-RateLimit-Reset", "60")
		}
		rest := strings.TrimPrefix(request.URL.Path, "/public-api/v3/")
		f.serveReplica(w, request, rest, label, n)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// replicaBareLists serve a bare JSON array instead of an itens envelope.
var replicaBareLists = map[string]bool{
	"crm/estagios":       true,
	"depositos":          true,
	"orcamentos/modelos": true,
}

// replicaSingles serve one JSON object instead of a list.
var replicaSingles = map[string]bool{
	"categorias/todas": true,
	"info":             true,
}

// serveReplica answers with the body shape each replica endpoint reads: an
// itens envelope for lists, a bare array for the two array lists, one
// object for the two singles and details, and empty pages for child paths.
// Only the produtos list carries items, which keeps backfill tests fast;
// every other list is empty but well-formed.
func (f *fakeOlist) serveReplica(w http.ResponseWriter, request *http.Request, rest, label string, n int) {
	switch {
	case replicaSingles[rest]:
		fmt.Fprintf(w, `{"id":1,"descricao":%q}`, "single-"+label)
		return
	case replicaBareLists[rest]:
		fmt.Fprint(w, `[]`)
		return
	case isReplicaChild(rest):
		if strings.HasSuffix(rest, "/anexos") || strings.HasSuffix(rest, "/kit") {
			fmt.Fprint(w, `[]`)
			return
		}
		if strings.HasSuffix(rest, "/fabricado") || strings.HasSuffix(rest, "/tags") || strings.HasSuffix(rest, "/link") || strings.HasSuffix(rest, "/etiquetas") {
			http.NotFound(w, request)
			return
		}
		if strings.Contains(rest, "/recebimentos") || strings.Contains(rest, "/marcadores") {
			fmt.Fprint(w, `[]`)
			return
		}
		fmt.Fprint(w, `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)
		return
	}
	if id, ok := replicaDetailID(rest); ok {
		fmt.Fprintf(w, `{"id":%s,"descricao":%q}`, id, "detail-"+label+"-"+id)
		return
	}
	var items []string
	if rest == "produtos" {
		offset := 0
		fmt.Sscanf(request.URL.Query().Get("offset"), "%d", &offset)
		for i := offset + 1; i <= n && i <= offset+100; i++ {
			items = append(items, fmt.Sprintf(`{"id":%d,"descricao":%q}`, i, fmt.Sprintf("product-%s-%d", label, i)))
		}
		fmt.Fprintf(w, `{"itens":[%s],"paginacao":{"limit":100,"offset":%d,"total":%d}}`,
			strings.Join(items, ","), offset, n)
		return
	}
	fmt.Fprint(w, `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)
}

// isReplicaChild reports the per-parent paths the engine derives from its
// child templates.
func isReplicaChild(rest string) bool {
	parts := strings.Split(strings.TrimPrefix(rest, "/public-api/v3/"), "/")
	if len(parts) == 3 && parts[0] == "produtos" && parts[2] == "tags" {
		id, err := strconv.ParseInt(parts[1], 10, 64)
		return err == nil && id > 0
	}
	for _, marker := range []string{"/custos", "/logs-movimentacao", "/logs-alteracao", "/recebimentos", "/marcadores", "/acoes", "/anotacoes", "/anexos", "/kit", "/fabricado", "/pessoas", "/link", "/etiquetas"} {
		if strings.Contains(rest, marker) {
			return true
		}
	}
	return false
}

// replicaDetailID splits the trailing numeric id off a detail path.
func replicaDetailID(rest string) (string, bool) {
	_, id, ok := strings.Cut(rest, "/")
	if !ok || isReplicaChild(rest) {
		return "", false
	}
	// Child paths carry extra segments; only one-level details land here.
	if strings.Contains(id, "/") {
		return "", false
	}
	for _, digit := range id {
		if digit < '0' || digit > '9' {
			return "", false
		}
	}
	if id == "" {
		return "", false
	}
	return id, true
}

func (f *fakeOlist) requests() []olistReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]olistReq(nil), f.reqs...)
}

// setQuota makes the fake report X-RateLimit headers like Olist does.
func (f *fakeOlist) setQuota(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.quota = on
}

// ownerHash builds an argon2id hash of ownerPassword with the minimum allowed costs.
func ownerHash(t *testing.T) string {
	t.Helper()
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	key := argon2.IDKey([]byte(ownerPassword), salt, 1, 8192, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=8192,t=1,p=1$%s$%s",
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// fixture is one composed runtime with its fake provider and Olist API.
type fixture struct {
	rt       *Runtime
	provider *fakeProvider
	olist    *fakeOlist
	dir      string
}

// setup composes two accounts. Account a allows readsPerMinute reads per minute.
func setup(t *testing.T, owner func(*http.Request) (string, error), readsPerMinute int) *fixture {
	t.Helper()
	dir := t.TempDir()
	secretPathA := filepath.Join(dir, "secret-a.txt")
	secretPathB := filepath.Join(dir, "secret-b.txt")
	if err := os.WriteFile(secretPathA, []byte(secretA+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretPathB, []byte(secretB+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := fmt.Sprintf(`{
		"listen": "127.0.0.1:0",
		"public_url": %q,
		"data_dir": %q,
		"owner_password_hash": %q,
		"token_key_file": %q,
		"sync_interval_minutes": 15,
		"accounts": [
			{"id":"acc-a","display_name":"Account A","client_id":"client-a","client_secret_file":%q,"reads_per_minute":%d},
			{"id":"acc-b","display_name":"Account B","client_id":"client-b","client_secret_file":%q,"reads_per_minute":140}
		]
	}`, publicOrigin, dir, testOwnerHash(t), testTokenKeyFile(t), secretPathA, readsPerMinute, secretPathB)
	cfg, err := config.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	provider := newFakeProvider(t)
	olistAPI := newFakeOlist(t, map[string]int{"a": 3, "b": 2})
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	rt, err := New(context.Background(), Options{
		Config:        cfg,
		OwnerAuth:     owner,
		TokenKey:      key,
		OAuthAuthURL:  "https://accounts.example/authorize",
		OAuthTokenURL: provider.srv.URL + "/token",
		APIBaseURL:    olistAPI.srv.URL + "/public-api/v3",
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { rt.Close() })
	return &fixture{rt: rt, provider: provider, olist: olistAPI, dir: dir}
}

func acceptOwner(*http.Request) (string, error) { return "owner", nil }

func refuseOwner(*http.Request) (string, error) { return "", errors.New("not the owner") }

// startFlow posts the admin start form for an account and returns the state.
func startFlow(t *testing.T, rt *Runtime, account string) (*httptest.ResponseRecorder, string) {
	t.Helper()
	form := url.Values{"account": {account}}
	r := httptest.NewRequest(http.MethodPost, "/oauth/olist/start", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", publicOrigin)
	rec := httptest.NewRecorder()
	rt.Admin().Start(rec, r)
	if rec.Code != http.StatusSeeOther {
		return rec, ""
	}
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return rec, loc.Query().Get("state")
}

func callback(rt *Runtime, state, code string) *httptest.ResponseRecorder {
	q := url.Values{"state": {state}, "code": {code}}
	r := httptest.NewRequest(http.MethodGet, "/oauth/olist/callback?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	rt.Admin().Callback(rec, r)
	return rec
}

// connect runs the whole owner-driven flow for an account.
func connect(t *testing.T, rt *Runtime, account, code string) {
	t.Helper()
	rec, state := startFlow(t, rt, account)
	if state == "" {
		t.Fatalf("start for %s returned %d", account, rec.Code)
	}
	if got := callback(rt, state, code); got.Code != http.StatusOK {
		t.Fatalf("callback for %s returned %d", account, got.Code)
	}
}

// replicaCount counts the rows one account holds in a replica table.
func replicaCount(t *testing.T, rt *Runtime, account, table string) int {
	t.Helper()
	var total int
	query := "SELECT COUNT(*) FROM " + table + " WHERE account_id = ?"
	if err := rt.Replica().QueryRowContext(context.Background(), query, account).Scan(&total); err != nil {
		t.Fatal(err)
	}
	return total
}

func TestNewRejectsInvalidOptions(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, "s.txt")
	if err := os.WriteFile(secret, []byte(secretA), 0o600); err != nil {
		t.Fatal(err)
	}
	base := func() *config.Config {
		cfg, err := config.Parse([]byte(fmt.Sprintf(`{"listen":"127.0.0.1:0","public_url":%q,"data_dir":%q,
			"owner_password_hash":%q,"token_key_file":%q,"sync_interval_minutes":15,
			"accounts":[{"id":"acc-a","display_name":"A","client_id":"client-a","client_secret_file":%q,"reads_per_minute":30}]}`,
			publicOrigin, dir, testOwnerHash(t), testTokenKeyFile(t), secret)))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	key := make([]byte, 32)
	cases := map[string]func(o *Options){
		"nil config":        func(o *Options) { o.Config = nil },
		"nil owner":         func(o *Options) { o.OwnerAuth = nil },
		"short key":         func(o *Options) { o.TokenKey = make([]byte, 16) },
		"http auth url":     func(o *Options) { o.OAuthAuthURL = "http://accounts.example/auth" },
		"remote http token": func(o *Options) { o.OAuthTokenURL = "http://accounts.example/token" },
		"userinfo in url":   func(o *Options) { o.OAuthTokenURL = "https://user:pw@accounts.example/token" },
		"unreadable secret": func(o *Options) { o.ReadSecret = func(string) ([]byte, error) { return nil, errors.New("denied") } },
		"empty secret":      func(o *Options) { o.ReadSecret = func(string) ([]byte, error) { return []byte(" \n"), nil } },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			opts := Options{Config: base(), OwnerAuth: acceptOwner, TokenKey: key}
			mutate(&opts)
			rt, err := New(context.Background(), opts)
			if err == nil {
				rt.Close()
				t.Fatal("invalid options accepted")
			}
			if strings.Contains(err.Error(), secretA) {
				t.Fatal("error message leaks a client secret")
			}
		})
	}
	relative := base()
	relative.DataDir = "relative/dir"
	if _, err := New(context.Background(), Options{Config: relative, OwnerAuth: acceptOwner, TokenKey: key}); err == nil {
		t.Fatal("relative data directory accepted")
	}
}

func TestAccountSelectionRefusesUnknownAccounts(t *testing.T) {
	f := setup(t, acceptOwner, 30)
	if got := f.rt.Accounts(); len(got) != 2 || got[0] != "acc-a" || got[1] != "acc-b" {
		t.Fatalf("accounts = %v", got)
	}
	for _, account := range []string{"", "missing", "ACC-A", "acc-a ", "acc-a&account=acc-b"} {
		rec, state := startFlow(t, f.rt, account)
		if state != "" || rec.Code != http.StatusBadRequest {
			t.Fatalf("account %q: start returned %d", account, rec.Code)
		}
	}
	rec, state := startFlow(t, f.rt, "acc-b")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("configured account refused: %d", rec.Code)
	}
	loc, _ := url.Parse(rec.Header().Get("Location"))
	if loc.Query().Get("client_id") != "client-b" {
		t.Fatalf("authorization URL carries client %q, want client-b", loc.Query().Get("client_id"))
	}
	if loc.Query().Get("redirect_uri") != publicOrigin+CallbackPath {
		t.Fatalf("redirect_uri = %q, want the shared callback", loc.Query().Get("redirect_uri"))
	}
	if strings.Contains(rec.Header().Get("Location"), secretB) {
		t.Fatal("authorization URL leaks the client secret")
	}
	// The state is bound to acc-b, so a callback completes that account only.
	if got := callback(f.rt, state, "code-b"); got.Code != http.StatusOK {
		t.Fatalf("callback returned %d", got.Code)
	}
	if replicaCount(t, f.rt, "acc-a", "products") != 0 {
		t.Fatal("callback for acc-b touched acc-a")
	}
}

func TestOwnerRejectionBlocksStartAndCallback(t *testing.T) {
	f := setup(t, refuseOwner, 30)
	rec, state := startFlow(t, f.rt, "acc-a")
	if rec.Code != http.StatusUnauthorized || state != "" {
		t.Fatalf("unauthenticated start returned %d", rec.Code)
	}
	if n := f.rt.states.Len(); n != 0 {
		t.Fatalf("unauthenticated start issued %d states", n)
	}
	if got := callback(f.rt, "anything", "code-a"); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated callback returned %d", got.Code)
	}
	if f.provider.callCount() != 0 {
		t.Fatal("unauthenticated callback reached the provider")
	}
}

// The real owner manager enforces CSRF on Start. Without a token the owner is
// refused, so no authorization flow begins.
func TestRealOwnerEnforcesCSRFOnStart(t *testing.T) {
	ownerMgr, err := owner.New(owner.Config{PasswordHash: ownerHash(t), PublicOrigin: publicOrigin})
	if err != nil {
		t.Fatal(err)
	}
	f := setup(t, ownerMgr.Owner, 30)

	login := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(url.Values{"password": {ownerPassword}}.Encode()))
	login.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	login.Header.Set("Origin", publicOrigin)
	login.RemoteAddr = "203.0.113.4:1000"
	loginRec := httptest.NewRecorder()
	ownerMgr.Login(loginRec, login)
	var cookie *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == owner.CookieName {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatalf("owner login failed: %d", loginRec.Code)
	}

	form := url.Values{"account": {"acc-a"}}
	noCSRF := httptest.NewRequest(http.MethodPost, "/oauth/olist/start", strings.NewReader(form.Encode()))
	noCSRF.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	noCSRF.Header.Set("Origin", publicOrigin)
	noCSRF.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.rt.Admin().Start(rec, noCSRF)
	if rec.Code != http.StatusUnauthorized || f.rt.states.Len() != 0 {
		t.Fatalf("start without CSRF returned %d with %d states", rec.Code, f.rt.states.Len())
	}

	withCSRF := httptest.NewRequest(http.MethodPost, "/oauth/olist/start", strings.NewReader(form.Encode()))
	withCSRF.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	withCSRF.Header.Set("Origin", publicOrigin)
	withCSRF.AddCookie(cookie)
	token, err := ownerMgr.CSRFToken(withCSRF)
	if err != nil {
		t.Fatal(err)
	}
	withCSRF.Header.Set(owner.CSRFHeader, token)
	rec = httptest.NewRecorder()
	f.rt.Admin().Start(rec, withCSRF)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("start with CSRF returned %d", rec.Code)
	}
}

func TestTokenExchangePersistsToken(t *testing.T) {
	f := setup(t, acceptOwner, 60)
	connect(t, f.rt, "acc-a", "code-a")

	if f.provider.callCount() != 1 {
		t.Fatalf("provider contacted %d times during the exchange, want 1", f.provider.callCount())
	}
	// The refresh token is stored encrypted, and the store can read it back.
	saved, err := f.rt.tokens.Get(context.Background(), "acc-a")
	if err != nil {
		t.Fatalf("exchanged token not persisted: %v", err)
	}
	if saved.RefreshToken != "refresh-a-1" || saved.AccessToken != "tok-a-1" {
		t.Fatal("persisted token does not match the provider response")
	}
	if !saved.Expiry.After(time.Now().Add(3 * time.Hour)) {
		t.Fatal("persisted expiry is not the provider's 4-hour lifetime")
	}
	// The client secret reached the provider only in the token request. Check
	// the provider accepted the right client, and nothing else.
	if got := f.provider.seenClients; len(got) != 1 || got[0] != "client-a" {
		t.Fatalf("provider saw clients %v, want [client-a]", got)
	}

	if !f.rt.Connected(context.Background(), "acc-a") {
		t.Fatal("acc-a does not read as connected after the exchange")
	}
	if f.rt.Connected(context.Background(), "acc-b") {
		t.Fatal("acc-b reads as connected although it never exchanged")
	}
}

func TestQuotaHeadersTeachLimiterAndLog(t *testing.T) {
	// Olist reports the shared quota in every response. The runtime feeds the
	// report to the account's limiter and logs the learned limit once.
	f := setup(t, acceptOwner, 60)
	connect(t, f.rt, "acc-a", "code-a")
	f.olist.setQuota(true)

	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	reader, ok := f.rt.OnDemandReader("acc-a")
	if !ok {
		t.Fatal("the account has no agent-facing reader")
	}
	if _, err := reader.Get(context.Background(), "/produtos/1", nil); err != nil {
		t.Fatalf("on-demand read: %v", err)
	}
	if got := f.rt.accounts["acc-a"].limiter.Limit(); got != 60 {
		t.Fatalf("learned limit = %d, want 60 from X-RateLimit-Limit", got)
	}
	want := "olist rate limit for account acc-a: 60 requests per minute (from X-RateLimit-Limit)"
	if !strings.Contains(buf.String(), want) {
		t.Fatalf("log = %q, want line %q", buf.String(), want)
	}
	// A repeat report of the same limit is not news: no second line.
	buf.Reset()
	if _, err := reader.Get(context.Background(), "/produtos/2", nil); err != nil {
		t.Fatalf("second on-demand read: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("repeat quota report logged %q, want silence", buf.String())
	}
}

func TestSyncOnceWritesReplicaProductsAndIsolatesAccounts(t *testing.T) {
	// A high fallback keeps the background pacing at its one-second floor
	// so the backfill finishes quickly.
	f := setup(t, acceptOwner, 6000)
	connect(t, f.rt, "acc-a", "code-a")
	connect(t, f.rt, "acc-b", "code-b")

	if err := f.rt.SyncOnce(context.Background(), "acc-a"); err != nil {
		t.Fatalf("sync: %v", err)
	}

	if got := replicaCount(t, f.rt, "acc-a", "products"); got != 3 {
		t.Fatalf("acc-a products = %d, want 3", got)
	}
	if got := replicaCount(t, f.rt, "acc-b", "products"); got != 0 {
		t.Fatalf("acc-b products = %d, want 0 when only acc-a synced", got)
	}
	// Each stored product carries acc-a's label, and every request used
	// acc-a's token only.
	rows, err := f.rt.Replica().QueryContext(context.Background(), "SELECT descricao FROM products WHERE account_id = 'acc-a'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var descricao sql.NullString
		if err := rows.Scan(&descricao); err != nil {
			t.Fatal(err)
		}
		if !descricao.Valid || !strings.Contains(descricao.String, "detail-a-") {
			t.Fatalf("acc-a stored a product from another account: %q", descricao.String)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, req := range f.olist.requests() {
		if req.token != "tok-a-1" {
			t.Fatalf("sync request used token %q, want acc-a's token", req.token)
		}
	}
}

func TestSyncWithoutConnectionFailsClosed(t *testing.T) {
	f := setup(t, acceptOwner, 6000)
	err := f.rt.SyncOnce(context.Background(), "acc-a")
	if err == nil {
		t.Fatal("sync succeeded for an account that never connected")
	}
	if got := replicaCount(t, f.rt, "acc-a", "products"); got != 0 {
		t.Fatalf("products stored = %d, want 0 for an unconnected account", got)
	}
	if !errors.Is(err, olistauth.ErrReauthorization) {
		t.Fatalf("sync error = %v, want the reauthorization error", err)
	}
	// The cycle stops at the first authorization failure: one endpoint is attempted.
	var attempted int
	if scanErr := f.rt.Replica().QueryRowContext(context.Background(), "SELECT COUNT(*) FROM sync_progress WHERE account_id = ? AND state = 'error'", "acc-a").Scan(&attempted); scanErr != nil {
		t.Fatal(scanErr)
	}
	if attempted != 1 {
		t.Fatalf("endpoints failed = %d, want 1 (the cycle must stop at the first authorization failure)", attempted)
	}
	var failedEndpoint, lastError, nextAttempt string
	if scanErr := f.rt.Replica().QueryRowContext(context.Background(), "SELECT endpoint, COALESCE(last_error, ''), COALESCE(next_attempt_at, '') FROM sync_progress WHERE account_id = ? AND state = 'error'", "acc-a").Scan(&failedEndpoint, &lastError, &nextAttempt); scanErr != nil {
		t.Fatal(scanErr)
	}
	if !strings.Contains(lastError, "reauthorization") {
		t.Fatalf("%s last_error = %q, want the reauthorization text", failedEndpoint, lastError)
	}
	if nextAttempt == "" {
		t.Fatalf("%s next_attempt_at is empty, want a backoff timestamp", failedEndpoint)
	}
}

func TestSyncOnceWritesNothingWhenCancelled(t *testing.T) {
	f := setup(t, acceptOwner, 6000)
	connect(t, f.rt, "acc-a", "code-a")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := f.rt.SyncOnce(ctx, "acc-a")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if got := replicaCount(t, f.rt, "acc-a", "products"); got != 0 {
		t.Fatalf("products stored = %d, want 0 after a cancelled sync", got)
	}
	if len(f.olist.requests()) != 0 {
		t.Fatalf("cancelled sync reached Olist: %d requests", len(f.olist.requests()))
	}
}

func TestSyncOnceRejectsUnknownAccount(t *testing.T) {
	f := setup(t, acceptOwner, 6000)
	if err := f.rt.SyncOnce(context.Background(), "missing"); err == nil {
		t.Fatal("sync ran for an unknown account")
	}
}

func TestSecretsNeverAppearInResponses(t *testing.T) {
	f := setup(t, acceptOwner, 60)
	rec, state := startFlow(t, f.rt, "acc-a")
	bad := callback(f.rt, "unknown-state", "code-a")
	good := callback(f.rt, state, "code-a")
	for _, body := range []string{rec.Body.String(), rec.Header().Get("Location"), bad.Body.String(), good.Body.String()} {
		for _, secret := range []string{secretA, secretB, "tok-a-1", "refresh-a-1"} {
			if strings.Contains(body, secret) {
				t.Fatal("a handler response leaks a credential")
			}
		}
	}
}

func TestCloseReleasesDatabases(t *testing.T) {
	f := setup(t, acceptOwner, 60)
	if err := f.rt.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.rt.tokens.Get(context.Background(), "acc-a"); err == nil {
		t.Fatal("token store still usable after Close")
	}
	// Both database files exist under the data directory, with private modes for the token store.
	for _, name := range []string{"control.db", "replica.db"} {
		if _, err := os.Stat(filepath.Join(f.dir, name)); err != nil {
			t.Fatalf("%s missing: %v", name, err)
		}
	}
	if err := f.rt.Replica().QueryRowContext(context.Background(), "SELECT COUNT(*) FROM products").Scan(new(int)); err == nil {
		t.Fatal("replica still usable after Close")
	}
	info, err := os.Stat(filepath.Join(f.dir, "control.db"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("control.db mode = %v, %v", info.Mode().Perm(), err)
	}
}

// The token store is exercised through the runtime, so its encryption must hold
// for the persisted row: the raw access token is not in the file.
func TestPersistedTokenIsEncryptedOnDisk(t *testing.T) {
	f := setup(t, acceptOwner, 60)
	connect(t, f.rt, "acc-a", "code-a")
	if err := f.rt.Close(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"control.db", "control.db-wal"} {
		raw, err := os.ReadFile(filepath.Join(f.dir, name))
		if err != nil {
			continue
		}
		if bytes.Contains(raw, []byte("refresh-a-1")) || bytes.Contains(raw, []byte("tok-a-1")) {
			t.Fatalf("plaintext token found in %s", name)
		}
	}
}

func TestSyncOnceCancelledWhileWaitingForAccount(t *testing.T) {
	a := &account{syncSlot: make(chan struct{}, 1)}
	a.syncSlot <- struct{}{}
	rt := &Runtime{accounts: map[string]*account{"a": a}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := rt.SyncOnce(ctx, "a"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

func TestSyncChildrenUseCurrentAccountWrites(t *testing.T) {
	f := setup(t, acceptOwner, 6000)
	connect(t, f.rt, "acc-a", "code-a")
	connect(t, f.rt, "acc-b", "code-b")
	for _, account := range []string{"acc-a", "acc-b"} {
		if err := f.rt.SyncOnce(context.Background(), account); err != nil {
			t.Fatal(err)
		}
	}
	counts := map[string]map[string]int{"tok-a-1": {}, "tok-b-1": {}}
	for _, req := range f.olist.requests() {
		if strings.HasSuffix(req.path, "/custos") {
			counts[req.token][req.path]++
		}
	}
	for token, n := range map[string]int{"tok-a-1": 3, "tok-b-1": 2} {
		if len(counts[token]) != n {
			t.Fatalf("%s: child requests %v", token, counts[token])
		}
		for i := 1; i <= n; i++ {
			path := fmt.Sprintf("/public-api/v3/produtos/%d/custos", i)
			if counts[token][path] != 1 {
				t.Fatalf("%s: requests %v", token, counts[token])
			}
		}
	}
}

func TestSyncEmptyParentsSkipChildren(t *testing.T) {
	f := setup(t, acceptOwner, 6000)
	f.olist.mu.Lock()
	f.olist.counts["a"] = 0
	f.olist.mu.Unlock()
	connect(t, f.rt, "acc-a", "code-a")
	if err := f.rt.SyncOnce(context.Background(), "acc-a"); err != nil {
		t.Fatal(err)
	}
	for _, req := range f.olist.requests() {
		if isReplicaChild(req.path) {
			t.Fatalf("unexpected child request %s", req.path)
		}
	}
}

func TestSyncChildErrorContinuesOtherChildren(t *testing.T) {
	f := setup(t, acceptOwner, 6000)
	f.olist.mu.Lock()
	f.olist.failChild = "/custos"
	f.olist.mu.Unlock()
	connect(t, f.rt, "acc-a", "code-a")
	if err := f.rt.SyncOnce(context.Background(), "acc-a"); err == nil {
		t.Fatal("expected child error")
	}
	found := false
	for _, req := range f.olist.requests() {
		if strings.HasSuffix(req.path, "/logs-alteracao") {
			found = true
		}
	}
	if !found {
		t.Fatal("later child endpoint did not run")
	}
	var status string
	if err := f.rt.replicaReader.QueryRow(`SELECT state FROM sync_progress WHERE account_id = ? AND endpoint = ?`, "acc-a", "product_costs:1").Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "error" {
		t.Fatalf("status = %q", status)
	}
}
