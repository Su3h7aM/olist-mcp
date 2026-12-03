package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

type failingStore struct {
	Store
}

func (s failingStore) SaveTokens(context.Context, string, []byte, storage.Tokens, ...storage.AuthorizationActor) error {
	return errors.New("private database error")
}

func TestAuthorizationPostgres(t *testing.T) {
	pool, store := testStore(t)
	ctx := testContext(t)
	a, clientID := addAccount(t, pool, store)
	slug := a.Slug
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
			if r.Form.Get("client_secret") != fakeClientSecret || r.Form.Get("client_id") != clientID {
				t.Error("client credentials missing")
			}
			if tokenFail {
				http.Error(w, "fake-secret fake-code", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"access_token":"fake-access","refresh_token":"fake-refresh","token_type":"Bearer","expires_in":3600,"refresh_expires_in":7200}`)
		default:
			t.Errorf("authorization requested %s", r.URL.Path)
			http.Error(w, "forbidden", http.StatusForbidden)
		}
	}))
	defer fake.Close()
	m := New(store, Config{AuthorizationURL: fake.URL + "/auth", TokenURL: fake.URL + "/token", RedirectURL: "http://localhost/callback", StateTTL: time.Minute, PKCE: true})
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
		for _, secret := range []string{"fake-secret", "fake-code", "fake-access", "fake-refresh", verifier} {
			if secret != "" && strings.Contains(w.Body.String(), secret) {
				t.Errorf("secret in response")
			}
		}
		return w
	}
	if _, err := m.Token(ctx, a.ID); err != ErrNotAuthorized {
		t.Fatalf("pending account token: %v", err)
	}
	noPKCE := New(store, Config{AuthorizationURL: fake.URL + "/auth", TokenURL: fake.URL + "/token", RedirectURL: "http://localhost/callback", StateTTL: time.Minute})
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
	if state, err := store.ConsumeState(ctx, noPKCEHash[:], nil, time.Now()); err != nil || state.Verifier != "" {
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
		go func() {
			defer wg.Done()
			_, err := store.ConsumeState(ctx, concurrentHash[:], nil, time.Now())
			results <- err
		}()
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
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Account "+slug+" is authorized.") {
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
	clock := newFakeClock()
	clock.Advance(2 * m.config.StateTTL)
	lateConfig := m.config
	lateConfig.Clock = clock
	w = httptest.NewRecorder()
	New(store, lateConfig).Callback(w, httptest.NewRequest("GET", "/callback?state="+url.QueryEscape(state)+"&code=fake-code", nil))
	if w.Code != 400 {
		t.Fatal("expired state accepted")
	}
	state, _ = makeState()
	if result := m.CompleteAuthorization(ctx, url.Values{"state": {state}, "error": {"access_denied"}}, nil, netip.Addr{}); result.Status != 400 || !result.Denied || result.Failure != accounts.FailureDenied {
		t.Fatalf("denial: %+v", result)
	}
	if w := callback(state, "&code=fake-code"); w.Code != 400 {
		t.Fatal("denied state reused")
	}
	state, _ = makeState()
	tokenFail = true
	if result := m.CompleteAuthorization(ctx, url.Values{"state": {state}, "code": {"fake-code"}}, nil, netip.Addr{}); result.Status != 502 || result.Failure != accounts.FailureClient {
		t.Fatalf("token failure: %+v", result)
	}
	state, _ = makeState()
	if result := m.CompleteAuthorization(ctx, url.Values{"state": {state}, "error": {"invalid_client"}}, nil, netip.Addr{}); result.Failure != accounts.FailureClient {
		t.Fatalf("client rejected at consent: %+v", result)
	}
	tokenFail = false
	// The first authorization binds no company identity, and the account still
	// counts as authorized.
	var sealed storage.SealedColumns
	var bound bool
	if err := pool.QueryRow(ctx, "SELECT identity_key_id IS NOT NULL FROM accounts WHERE id=$1", a.ID).Scan(&bound); err != nil || bound {
		t.Fatal("identity bound without one", err)
	}
	if err := store.DeleteAccount(ctx, slug, storage.AuditEvent{Action: "account.delete"}); !errors.Is(err, storage.ErrAccountAuthorized) {
		t.Fatalf("delete of an authorized account: %v", err)
	}
	// An account of an earlier version keeps its stored identity.
	if err := store.SaveTokens(ctx, a.ID, []byte("11111111111111"), storage.Tokens{Access: "old-access", Refresh: "old-refresh", AccessExpiry: time.Now().Add(time.Hour), ObtainedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	identityColumns := func() string {
		t.Helper()
		if err := pool.QueryRow(ctx, "SELECT identity_key_id,identity_nonce,identity_ciphertext FROM accounts WHERE id=$1", a.ID).Scan(sealed.Destinations()...); err != nil {
			t.Fatal(err)
		}
		plain, err := store.Open(a.ID, storage.FieldIdentity, sealed)
		if err != nil || string(plain) != "11111111111111" || strings.Contains(string(sealed.Ciphertext), string(plain)) {
			t.Fatal("identity was not sealed", err)
		}
		return fmt.Sprintf("%s %x %x", sealed.KeyID, sealed.Nonce, sealed.Ciphertext)
	}
	before := identityColumns()
	state, _ = makeState()
	if w := callback(state, "&code=fake-code"); w.Code != http.StatusOK {
		t.Fatalf("second authorization: %d %s", w.Code, w.Body)
	}
	if identityColumns() != before {
		t.Fatal("authorization changed the stored identity")
	}
	var version int
	var refreshExpiry *time.Time
	var ciphertext []byte
	if err := pool.QueryRow(ctx, "SELECT version,refresh_expires_at,access_ciphertext FROM oauth_tokens WHERE account_id=$1", a.ID).Scan(&version, &refreshExpiry, &ciphertext); err != nil {
		t.Fatal(err)
	}
	if version != 3 || refreshExpiry == nil || strings.Contains(string(ciphertext), "fake-access") {
		t.Fatal("invalid persisted tokens")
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
	if got, err := m.Token(ctx, a.ID); err != nil || got != "fake-access" {
		t.Fatalf("expired token was not refreshed: %v", err)
	}
	if err := pool.QueryRow(ctx, "SELECT version FROM oauth_tokens WHERE account_id=$1", a.ID).Scan(&version); err != nil || version != 4 {
		t.Fatal("refresh did not store the pair", version, err)
	}

	// Dashboard-initiated state requires the matching browser nonce hash and
	// does not consume the state when the nonce is missing or wrong.
	if err := store.CreateUser(ctx, "oauth_user_"+slug, "fake-hash", storage.AuditEvent{Action: "user.create"}); err != nil {
		t.Fatal(err)
	}
	user, err := store.UserByName(ctx, "oauth_user_"+slug)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	sessHash := sha256.Sum256([]byte("session-" + slug))
	if err := store.StartSession(ctx, user, nil, sessHash[:], now, now.Add(time.Hour), now.Add(30*time.Minute), storage.AuditEvent{ActorID: user.ID, Action: "user.login"}); err != nil {
		t.Fatal(err)
	}
	nonceHash := sha256.Sum256([]byte("browser-nonce"))
	wrongHash := sha256.Sum256([]byte("wrong-browser-nonce"))
	boundURL, err := m.AuthorizeFor(ctx, slug, &storage.AuthorizationActor{
		SessionHash:      sessHash[:],
		BrowserNonceHash: nonceHash[:],
		Event:            storage.AuditEvent{ActorID: user.ID, Action: "account.authorize_start"},
	})
	if err != nil {
		t.Fatal(err)
	}
	boundParsed, err := url.Parse(boundURL)
	if err != nil {
		t.Fatal(err)
	}
	boundState := boundParsed.Query().Get("state")
	if res := m.CompleteAuthorization(ctx, url.Values{"state": {boundState}, "code": {"fake-code"}}, nil, netip.Addr{}); res.Status != http.StatusBadRequest {
		t.Fatalf("missing browser nonce: %+v", res)
	}
	if res := m.CompleteAuthorization(ctx, url.Values{"state": {boundState}, "code": {"fake-code"}}, wrongHash[:], netip.Addr{}); res.Status != http.StatusBadRequest {
		t.Fatalf("wrong browser nonce: %+v", res)
	}
	if res := m.CompleteAuthorization(ctx, url.Values{"state": {boundState}, "code": {"fake-code"}}, nonceHash[:], netip.Addr{}); res.Status != http.StatusOK {
		t.Fatalf("right browser nonce after failed attempts: %+v", res)
	}
}

func TestConcurrentIdentityBindingPostgres(t *testing.T) {
	pool, store := testStore(t)
	ctx := testContext(t)
	a, _ := addAccount(t, pool, store)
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
	state, err := store.TokenState(ctx, a.ID)
	if err != nil || state.Access != string(identity) || version != 1 {
		t.Fatalf("identity and token do not match: version %d, %v", version, err)
	}
}
