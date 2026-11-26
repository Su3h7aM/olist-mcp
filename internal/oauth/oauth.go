// Package oauth implements account authorization, access token retrieval and
// token refresh.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Store is the persistence boundary for authorization.
type Store interface {
	CredentialsBySlug(ctx context.Context, slug string) (credentials storage.Credentials, err error)
	CredentialsByID(ctx context.Context, accountID string) (credentials storage.Credentials, err error)
	SaveState(ctx context.Context, stateHash []byte, accountID, verifier string, expiry time.Time) (err error)
	ConsumeState(ctx context.Context, stateHash []byte, now time.Time) (accountID, verifier string, err error)
	SaveTokens(ctx context.Context, accountID string, identity []byte, tokens storage.Tokens) (err error)
	TokenState(ctx context.Context, accountID string) (state storage.TokenState, err error)
	UpdateTokens(ctx context.Context, accountID string, update func(current storage.TokenState) (change storage.TokenChange, err error)) (err error)
	RequireReauthorization(ctx context.Context, ref storage.TokenRef) (marked bool, err error)
	RefreshCandidates(ctx context.Context, expiringBy, obtainedBy time.Time) (refs []storage.TokenRef, err error)
}

// AuthorizationError describes an account authorization failure.
type AuthorizationError string

// Error returns the authorization failure description.
func (e AuthorizationError) Error() string { return string(e) }

const (
	// ErrNotAuthorized means that an account has no usable authorization.
	ErrNotAuthorized AuthorizationError = "not authorized"
	// ErrReauthorizationRequired means that only a new consent can give the
	// account a token.
	ErrReauthorizationRequired AuthorizationError = "reauthorization required"
	// ErrRefreshUnavailable means that the access token cannot be renewed now.
	// The stored tokens stay, and a later attempt can succeed.
	ErrRefreshUnavailable AuthorizationError = "token refresh unavailable"
)

// RefreshResult is the outcome of one token refresh.
type RefreshResult string

const (
	// RefreshSucceeded means that a new token pair was stored.
	RefreshSucceeded RefreshResult = "refreshed"
	// RefreshReauthorizationRequired means that a new consent is needed.
	RefreshReauthorizationRequired RefreshResult = "reauthorization_required"
	// RefreshUnavailable means that the provider could not renew the pair.
	RefreshUnavailable RefreshResult = "unavailable"
	// ClientTimeout bounds one provider request.
	ClientTimeout = 15 * time.Second
)

// Config holds the trusted upstream URLs and authorization settings.
type Config struct {
	// AuthorizationURL is the provider authorization endpoint.
	AuthorizationURL string
	// TokenURL is the provider token endpoint.
	TokenURL string
	// RedirectURL is the OAuth callback URL.
	RedirectURL string
	// APIURL is the Olist API base URL.
	APIURL string
	// StateTTL is the authorization state lifetime.
	StateTTL time.Duration
	// PKCE enables the PKCE challenge.
	PKCE bool
	// Refresh controls the token refresh.
	Refresh RefreshConfig
	// Clock tells the time. Nil selects the system clock.
	Clock Clock
	// Jitter returns a random duration from zero up to, but not including, its
	// argument, which is positive. Nil selects a uniform random value.
	Jitter func(time.Duration) time.Duration
	// OnRefresh reports a completed refresh without credentials. Nil reports nothing.
	OnRefresh func(accountSlug string, result RefreshResult)
	// Logger records refresh failures. Nil selects the default logger.
	Logger *slog.Logger
}

// Manager handles authorization, access to stored tokens and their refresh.
type Manager struct {
	store   Store
	config  Config
	client  *http.Client
	flights flightGroup
}

// New creates an authorization manager.
func New(store Store, cfg Config) *Manager {
	if cfg.Clock == nil {
		cfg.Clock = systemClock{}
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Manager{
		store:  store,
		config: cfg,
		client: &http.Client{
			Timeout:       ClientTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (m *Manager) oauthConfig(c storage.Credentials) oauth2.Config {
	return oauth2.Config{
		ClientID:     c.ClientID,
		ClientSecret: c.Secret,
		RedirectURL:  m.config.RedirectURL,
		Scopes:       []string{"openid"},
		Endpoint: oauth2.Endpoint{
			AuthURL:   m.config.AuthorizationURL,
			TokenURL:  m.config.TokenURL,
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}
}

// Authorize creates a single-use state and returns the consent URL.
func (m *Manager) Authorize(ctx context.Context, slug string) (string, error) {
	c, err := m.store.CredentialsBySlug(ctx, slug)
	if err != nil {
		return "", err
	}
	random := make([]byte, 32)
	if _, err = rand.Read(random); err != nil {
		return "", errors.New("cannot create state")
	}
	state := base64.RawURLEncoding.EncodeToString(random)
	hash := sha256.Sum256([]byte(state))
	verifier := ""
	var opts []oauth2.AuthCodeOption
	if m.config.PKCE {
		verifier = oauth2.GenerateVerifier()
		opts = append(opts, oauth2.S256ChallengeOption(verifier))
	}
	if err = m.store.SaveState(ctx, hash[:], c.Account.ID, verifier, m.config.Clock.Now().Add(m.config.StateTTL)); err != nil {
		return "", err
	}
	cfg := m.oauthConfig(c)
	return cfg.AuthCodeURL(state, opts...), nil
}

// Callback handles a provider response without exposing provider errors or credentials.
func (m *Manager) Callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fail := func(status int, msg string) { http.Error(w, msg, status) }
	if r.Method != http.MethodGet {
		fail(http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	q := r.URL.Query()
	if len(q["state"]) != 1 || q.Get("state") == "" {
		fail(http.StatusBadRequest, "Invalid authorization state")
		return
	}
	hash := sha256.Sum256([]byte(q.Get("state")))
	id, verifier, err := m.store.ConsumeState(r.Context(), hash[:], m.config.Clock.Now())
	if err != nil {
		fail(http.StatusBadRequest, "Invalid or expired authorization state")
		return
	}
	if q.Get("error") != "" {
		fail(http.StatusBadRequest, "Authorization was denied or failed")
		return
	}
	if len(q["code"]) != 1 || q.Get("code") == "" {
		fail(http.StatusBadRequest, "Missing authorization code")
		return
	}
	c, err := m.store.CredentialsByID(r.Context(), id)
	if err != nil {
		fail(http.StatusBadRequest, "Account is not available")
		return
	}
	cfg := m.oauthConfig(c)
	var opts []oauth2.AuthCodeOption
	if verifier != "" {
		opts = append(opts, oauth2.VerifierOption(verifier))
	}
	ctx := context.WithValue(r.Context(), oauth2.HTTPClient, m.client)
	obtained := m.config.Clock.Now()
	token, err := cfg.Exchange(ctx, q.Get("code"), opts...)
	if err != nil {
		fail(http.StatusBadGateway, "Token exchange failed")
		return
	}
	stored, err := storedTokens(token, obtained)
	if err != nil {
		fail(http.StatusBadGateway, "Invalid token response")
		return
	}
	identity, name, err := m.info(ctx, stored.Access)
	if err != nil {
		fail(http.StatusBadGateway, "Account identity check failed")
		return
	}
	if err := m.store.SaveTokens(ctx, id, identity, stored); err != nil {
		if errors.Is(err, storage.ErrIdentityMismatch) {
			fail(http.StatusConflict, fmt.Sprintf("This Olist login belongs to a different company than account %s. Log in with the correct Olist account.", c.Account.Slug))
		} else {
			fail(http.StatusInternalServerError, "Account authorization could not be saved")
		}
		return
	}
	fmt.Fprintf(w, "Account %s authorized: %s\n", c.Account.Slug, name)
}

func (m *Manager) info(ctx context.Context, access string) ([]byte, string, error) {
	var zero []byte
	u, err := url.Parse(m.config.APIURL)
	if err != nil {
		return zero, "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/info"
	u.RawQuery = ""
	u.Fragment = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return zero, "", err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	resp, err := m.client.Do(req)
	if err != nil {
		return zero, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return zero, "", errors.New("identity request failed")
	}
	var result struct {
		CPF  string `json:"cpfCnpj"`
		Name string `json:"razaoSocial"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result); err != nil || result.CPF == "" || result.Name == "" {
		return zero, "", errors.New("invalid identity response")
	}
	digits := make([]byte, 0, len(result.CPF))
	for i := 0; i < len(result.CPF); i++ {
		if result.CPF[i] >= '0' && result.CPF[i] <= '9' {
			digits = append(digits, result.CPF[i])
		}
	}
	if len(digits) == 0 {
		return zero, "", errors.New("invalid identity response")
	}
	return digits, result.Name, nil
}
