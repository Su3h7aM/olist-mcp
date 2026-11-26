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
	"net/netip"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Store is the persistence boundary for authorization.
type Store interface {
	CredentialsBySlug(ctx context.Context, slug string) (credentials storage.Credentials, err error)
	CredentialsByID(ctx context.Context, accountID string) (credentials storage.Credentials, err error)
	SaveState(ctx context.Context, stateHash []byte, accountID, verifier string, expiry time.Time, actor *storage.AuthorizationActor) error
	ConsumeState(ctx context.Context, stateHash, browserNonceHash []byte, now time.Time) (storage.AuthorizationState, error)
	SaveTokens(ctx context.Context, accountID string, identity []byte, tokens storage.Tokens, actors ...storage.AuthorizationActor) error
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
	return m.AuthorizeFor(ctx, slug, nil)
}

func (m *Manager) AuthorizeFor(ctx context.Context, slug string, actor *storage.AuthorizationActor) (string, error) {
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
	if err = m.store.SaveState(ctx, hash[:], c.Account.ID, verifier, m.config.Clock.Now().Add(m.config.StateTTL), actor); err != nil {
		return "", err
	}
	cfg := m.oauthConfig(c)
	return cfg.AuthCodeURL(state, opts...), nil
}

type AuthorizationResult struct {
	AccountID string
	ActorID   string
	Status    int
	Message   string
	// Denied is true when the operator refused consent at the provider.
	Denied bool
	// Failure is the reason category of a failed authorization of a known
	// account; empty on success or when the state is not valid.
	Failure accounts.Failure
}

// Callback handles a provider response without exposing provider errors or credentials.
func (m *Manager) Callback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	result := m.CompleteAuthorization(r.Context(), r.URL.Query(), nil, netip.Addr{})
	if result.Status != http.StatusOK {
		http.Error(w, result.Message, result.Status)
		return
	}
	fmt.Fprintln(w, result.Message)
}

func (m *Manager) CompleteAuthorization(ctx context.Context, q url.Values, browserNonceHash []byte, ip netip.Addr) AuthorizationResult {
	var result AuthorizationResult
	finish := func(status int, message string) AuthorizationResult {
		result.Status, result.Message = status, message
		return result
	}
	if len(q["state"]) != 1 || q.Get("state") == "" {
		return finish(http.StatusBadRequest, "Invalid authorization state")
	}
	hash := sha256.Sum256([]byte(q.Get("state")))
	state, err := m.store.ConsumeState(ctx, hash[:], browserNonceHash, m.config.Clock.Now())
	result.AccountID, result.ActorID = state.AccountID, state.ActorID
	if err != nil {
		return finish(http.StatusBadRequest, "Invalid or expired authorization state")
	}
	if q.Get("error") != "" {
		switch q.Get("error") {
		case "access_denied":
			result.Denied, result.Failure = true, accounts.FailureDenied
		case "invalid_client", "unauthorized_client":
			result.Failure = accounts.FailureClient
		default:
			result.Failure = accounts.FailureError
		}
		return finish(http.StatusBadRequest, "Authorization was denied or failed")
	}
	if len(q["code"]) != 1 || q.Get("code") == "" {
		result.Failure = accounts.FailureError
		return finish(http.StatusBadRequest, "Missing authorization code")
	}
	c, err := m.store.CredentialsByID(ctx, state.AccountID)
	if err != nil {
		result.Failure = accounts.FailureError
		return finish(http.StatusBadRequest, "Account is not available")
	}
	cfg := m.oauthConfig(c)
	var opts []oauth2.AuthCodeOption
	if state.Verifier != "" {
		opts = append(opts, oauth2.VerifierOption(state.Verifier))
	}
	ctx = context.WithValue(ctx, oauth2.HTTPClient, m.client)
	obtained := m.config.Clock.Now()
	token, err := cfg.Exchange(ctx, q.Get("code"), opts...)
	if err != nil {
		// The usual cause is a wrong client ID or secret.
		result.Failure = accounts.FailureClient
		return finish(http.StatusBadGateway, "Token exchange failed")
	}
	stored, err := storedTokens(token, obtained)
	if err != nil {
		result.Failure = accounts.FailureError
		return finish(http.StatusBadGateway, "Invalid token response")
	}
	identity, name, err := m.info(ctx, stored.Access)
	if err != nil {
		result.Failure = accounts.FailureError
		return finish(http.StatusBadGateway, "Account identity check failed")
	}
	var actors []storage.AuthorizationActor
	if state.ActorID != "" {
		actors = append(actors, storage.AuthorizationActor{SessionHash: state.SessionHash, Event: storage.AuditEvent{
			ActorID: state.ActorID, Action: "account.authorize", Target: state.AccountID, ClientIP: ip,
		}})
	}
	if err := m.store.SaveTokens(ctx, state.AccountID, identity, stored, actors...); err != nil {
		if errors.Is(err, storage.ErrIdentityMismatch) {
			result.Failure = accounts.FailureIdentity
			return finish(http.StatusConflict, fmt.Sprintf("This Olist login belongs to a different company than account %s. Log in with the correct Olist account.", c.Account.Slug))
		}
		result.Failure = accounts.FailureError
		return finish(http.StatusInternalServerError, "Account authorization could not be saved")
	}
	if state.ActorID != "" {
		return finish(http.StatusOK, fmt.Sprintf("Account %s is authorized.", c.Account.Slug))
	}
	return finish(http.StatusOK, fmt.Sprintf("Account %s authorized: %s", c.Account.Slug, name))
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
