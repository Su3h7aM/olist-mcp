package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/keyring"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/jackc/pgx/v5/pgxpool"
)

type failingStore struct {
	Store
}

func (s failingStore) SaveTokens(context.Context, string, []byte, storage.Tokens) error {
	return errors.New("private database error")
}

func TestAuthorizationPostgres(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "keys")
	if err := os.WriteFile(path, []byte(`{"active":"test","keys":{"test":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}}`), 0600); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	store := storage.New(pool, keys)
	slug := fmt.Sprintf("oauth_%d", time.Now().UnixNano())
	a, err := store.Add(ctx, slug, "Fictional", "fake-client", []byte("fake-secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"oauth_authorization_states", "oauth_tokens", "client_credentials", "accounts"} {
			col := "account_id"
			if table == "accounts" {
				col = "id"
			}
			_, _ = pool.Exec(context.Background(), "DELETE FROM "+table+" WHERE "+col+"=$1", a.ID)
		}
	})
	identity := "11111111111111"
	tokenFail := false
	var verifier string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				t.Error(err)
				return
			}
			verifier = r.Form.Get("code_verifier")
			if r.Form.Get("client_secret") != "fake-secret" || r.Form.Get("client_id") != "fake-client" {
				t.Error("client credentials missing")
			}
			if tokenFail {
				http.Error(w, "fake-secret fake-code", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"fake-access","refresh_token":"fake-refresh","token_type":"Bearer","expires_in":3600,"refresh_expires_in":7200}`)
		case "/info":
			if r.Header.Get("Authorization") != "Bearer fake-access" {
				t.Error("bearer missing")
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"cpfCnpj": identity, "razaoSocial": "Fictional Company"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer fake.Close()
	m := New(store, Config{AuthorizationURL: fake.URL + "/auth", TokenURL: fake.URL + "/token", APIURL: fake.URL, RedirectURL: "http://localhost/callback", StateTTL: time.Minute, PKCE: true})
	makeState := func() (string, string) {
		t.Helper()
		raw, err := m.Authorize(ctx, slug)
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		q := u.Query()
		if q.Get("scope") != "openid" || q.Get("code_challenge_method") != "S256" {
			t.Fatal("invalid authorization URL")
		}
		return q.Get("state"), q.Get("code_challenge")
	}
	callback := func(state, extra string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		m.Callback(w, httptest.NewRequest("GET", "/callback?state="+url.QueryEscape(state)+extra, nil))
		for _, secret := range []string{"fake-secret", "fake-code", "fake-access", "fake-refresh", identity, verifier} {
			if secret != "" && strings.Contains(w.Body.String(), secret) {
				t.Errorf("secret in response")
			}
		}
		return w
	}
	if _, err := m.Token(ctx, a.ID); err != ErrNotAuthorized {
		t.Fatalf("pending account token: %v", err)
	}
	noPKCE := New(store, Config{AuthorizationURL: fake.URL + "/auth", TokenURL: fake.URL + "/token", APIURL: fake.URL, RedirectURL: "http://localhost/callback", StateTTL: time.Minute})
	noPKCEURL, err := noPKCE.Authorize(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(noPKCEURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("code_challenge") != "" {
		t.Fatal("PKCE was not disabled")
	}
	noPKCEHash := sha256.Sum256([]byte(parsed.Query().Get("state")))
	if _, verifier, err := store.ConsumeState(ctx, noPKCEHash[:]); err != nil || verifier != "" {
		t.Fatal("unexpected verifier", err)
	}
	concurrentState, _ := makeState()
	concurrentHash := sha256.Sum256([]byte(concurrentState))
	var storedHash, storedCipher []byte
	if err := pool.QueryRow(ctx, "SELECT state_hash,verifier_ciphertext FROM oauth_authorization_states WHERE state_hash=$1", concurrentHash[:]).Scan(&storedHash, &storedCipher); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(storedHash), concurrentState) || len(storedCipher) == 0 {
		t.Fatal("state was not sealed")
	}
	var wg sync.WaitGroup
	results := make(chan error, 12)
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, _, err := store.ConsumeState(ctx, concurrentHash[:]); results <- err }()
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if err != storage.ErrNotFound {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatalf("state consumed %d times", successes)
	}
	state, challenge := makeState()
	w := callback(state, "&code=fake-code")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Fictional Company") {
		t.Fatalf("callback: %d %s", w.Code, w.Body)
	}
	digest := sha256.Sum256([]byte(verifier))
	if url.QueryEscape(challenge) == "" || challenge != base64.RawURLEncoding.EncodeToString(digest[:]) {
		t.Fatal("PKCE challenge mismatch")
	}
	got, err := m.Token(ctx, a.ID)
	if err != nil || got != "fake-access" {
		t.Fatal("token unavailable", err)
	}
	if w := callback(state, "&code=fake-code"); w.Code != 400 {
		t.Fatal("replayed state accepted")
	}
	if w := callback("unknown", "&code=fake-code"); w.Code != 400 {
		t.Fatal("unknown state accepted")
	}
	state, _ = makeState()
	hash := sha256.Sum256([]byte(state))
	if _, err := pool.Exec(ctx, "UPDATE oauth_authorization_states SET expires_at=now()-interval '1 second' WHERE state_hash=$1", hash[:]); err != nil {
		t.Fatal(err)
	}
	if w := callback(state, "&code=fake-code"); w.Code != 400 {
		t.Fatal("expired state accepted")
	}
	state, _ = makeState()
	if w := callback(state, "&error=access_denied"); w.Code != 400 {
		t.Fatal("denial accepted")
	}
	if w := callback(state, "&code=fake-code"); w.Code != 400 {
		t.Fatal("denied state reused")
	}
	state, _ = makeState()
	tokenFail = true
	if w := callback(state, "&code=fake-code"); w.Code != 502 {
		t.Fatal("token failure accepted")
	}
	tokenFail = false
	state, _ = makeState()
	identity = "22222222222222"
	if w := callback(state, "&code=fake-code"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "This Olist login belongs to a different company than account "+slug+". Log in with the correct Olist account.") {
		t.Fatalf("identity mismatch: %d %s", w.Code, w.Body)
	}
	var version int
	var refreshExpiry *time.Time
	var ciphertext []byte
	if err := pool.QueryRow(ctx, "SELECT version,refresh_expires_at,access_ciphertext FROM oauth_tokens WHERE account_id=$1", a.ID).Scan(&version, &refreshExpiry, &ciphertext); err != nil {
		t.Fatal(err)
	}
	if version != 1 || refreshExpiry == nil || strings.Contains(string(ciphertext), "fake-access") {
		t.Fatal("invalid persisted tokens")
	}
	identity = "11.111.111/1111-11"
	state, _ = makeState()
	if w := callback(state, "&code=fake-code"); w.Code != 200 {
		t.Fatal("second authorization failed")
	}
	if err := pool.QueryRow(ctx, "SELECT version FROM oauth_tokens WHERE account_id=$1", a.ID).Scan(&version); err != nil || version != 2 {
		t.Fatal("version did not increment", err)
	}
	var sealed storage.SealedColumns
	if err := pool.QueryRow(ctx, "SELECT identity_key_id,identity_nonce,identity_ciphertext FROM accounts WHERE id=$1", a.ID).Scan(sealed.Destinations()...); err != nil {
		t.Fatal(err)
	}
	plain, err := store.Open(a.ID, storage.FieldIdentity, sealed)
	if err != nil || string(plain) != "11111111111111" || strings.Contains(string(sealed.Ciphertext), string(plain)) {
		t.Fatal("identity was not normalized and sealed", err)
	}
	state, _ = makeState()
	failing := New(failingStore{Store: store}, m.config)
	w = httptest.NewRecorder()
	failing.Callback(w, httptest.NewRequest("GET", "/callback?state="+url.QueryEscape(state)+"&code=fake-code", nil))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "private database error") {
		t.Fatalf("save error: %d %s", w.Code, w.Body)
	}
	if _, err := pool.Exec(ctx, "UPDATE oauth_tokens SET access_expires_at=now()-interval '1 second' WHERE account_id=$1", a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Token(ctx, a.ID); err != ErrReauthorizationRequired {
		t.Fatalf("expired token: %v", err)
	}
}

func TestConcurrentIdentityBindingPostgres(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "keys")
	if err := os.WriteFile(path, []byte(`{"active":"test","keys":{"test":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}}`), 0600); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	store := storage.New(pool, keys)
	a, err := store.Add(ctx, fmt.Sprintf("race_%d", time.Now().UnixNano()), "Fictional", "client", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, table := range []string{"oauth_tokens", "client_credentials", "accounts"} {
			col := "account_id"
			if table == "accounts" {
				col = "id"
			}
			_, _ = pool.Exec(context.Background(), "DELETE FROM "+table+" WHERE "+col+"=$1", a.ID)
		}
	})
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, identity := range []string{"11111111111", "22222222222"} {
		go func(identity string) {
			<-start
			results <- store.SaveTokens(ctx, a.ID, []byte(identity), storage.Tokens{
				Access:       identity,
				Refresh:      "refresh",
				AccessExpiry: time.Now().Add(time.Hour),
				ObtainedAt:   time.Now(),
			})
		}(identity)
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, storage.ErrIdentityMismatch)) || (second == nil && errors.Is(first, storage.ErrIdentityMismatch))) {
		t.Fatalf("concurrent saves: %v, %v", first, second)
	}
	var sealed storage.SealedColumns
	var version int
	if err := pool.QueryRow(ctx, "SELECT identity_key_id,identity_nonce,identity_ciphertext,version FROM accounts JOIN oauth_tokens ON accounts.id=oauth_tokens.account_id WHERE accounts.id=$1", a.ID).Scan(&sealed.KeyID, &sealed.Nonce, &sealed.Ciphertext, &version); err != nil {
		t.Fatal(err)
	}
	identity, err := store.Open(a.ID, storage.FieldIdentity, sealed)
	if err != nil {
		t.Fatal(err)
	}
	token, _, _, err := store.AccessToken(ctx, a.ID)
	if err != nil || token != string(identity) || version != 1 {
		t.Fatalf("identity and token do not match: version %d, %v", version, err)
	}
}
