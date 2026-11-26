package oauth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"golang.org/x/oauth2"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/retry"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// RefreshConfig controls when and how the gateway refreshes token pairs.
type RefreshConfig struct {
	// AccessMargin is how long before its expiry an access token is replaced.
	AccessMargin time.Duration
	// DeadlineMargin is how long before the refresh deadline the refresh loop
	// replaces the pair of an idle account.
	DeadlineMargin time.Duration
	// Interval is the time between two passes of the refresh loop.
	Interval time.Duration
	// Retry bounds the attempts of one refresh when the result is uncertain.
	Retry retry.Policy
}

// Validate checks the ranges of the settings.
func (c RefreshConfig) Validate() error {
	switch {
	case c.AccessMargin < 0:
		return errors.New("oauth: Refresh.AccessMargin must not be negative")
	case c.DeadlineMargin < 0:
		return errors.New("oauth: Refresh.DeadlineMargin must not be negative")
	case c.Interval <= 0:
		return errors.New("oauth: Refresh.Interval must be positive")
	}
	if err := c.Retry.Validate(); err != nil {
		return fmt.Errorf("oauth: Refresh.Retry: %w", err)
	}
	return nil
}

// refresh replaces the token pair that ref names. Concurrent callers in this
// process share one refresh, and the account lock of the store serializes the
// instances. It returns nil also when another holder of the lock replaced the
// pair first, or when the account now needs a new consent: the caller reads the
// state again.
func (m *Manager) refresh(ctx context.Context, ref storage.TokenRef) error {
	return m.flights.do(ctx, ref, func(ctx context.Context) error {
		return m.refreshLocked(ctx, ref)
	})
}

func (m *Manager) refreshLocked(ctx context.Context, ref storage.TokenRef) error {
	log := m.config.Logger.With("account_id", ref.AccountID)
	credentials, err := m.store.CredentialsByID(ctx, ref.AccountID)
	var change storage.TokenChange
	var reason string
	var attempted bool
	if err == nil {
		log = log.With("account", credentials.Account.Slug)
		err = m.store.UpdateTokens(ctx, ref.AccountID, func(current storage.TokenState) (storage.TokenChange, error) {
			if current.Version != ref.Version || current.Status != accounts.StatusActive {
				return storage.TokenChange{}, nil
			}
			var err error
			attempted = true
			change, reason, err = m.decide(ctx, credentials, current.Tokens)
			return change, err
		})
	}
	if attempted && m.config.OnRefresh != nil {
		result := RefreshSucceeded
		switch {
		case change.RequireReauthorization || err != nil && change.Tokens != nil:
			result = RefreshReauthorizationRequired
		case err != nil:
			result = RefreshUnavailable
		}
		m.config.OnRefresh(credentials.Account.Slug, result)
	}
	switch {
	case err == nil:
		if change.RequireReauthorization {
			log.Warn("account needs a new authorization", "reason", reason)
		}
		return nil
	case change != (storage.TokenChange{}):
		// The decision is not stored. A new pair is lost then, and the provider
		// may have revoked the old one (D0039).
		marked, markErr := m.store.RequireReauthorization(ctx, ref)
		if markErr != nil {
			err = errors.Join(err, markErr)
		} else if marked {
			log.Warn("account needs a new authorization", "reason", "the refresh result was not stored", "error", err)
			return ErrReauthorizationRequired
		}
	case errors.Is(err, storage.ErrNotFound):
		return ErrNotAuthorized
	case errors.Is(err, context.Canceled):
		// All callers stopped waiting before there was a result.
		return err
	}
	log.Error("token refresh failed", "error", err)
	return err
}

// decide asks the provider for a new pair and applies the retry policy of
// D0039. The reason explains a change that requires a new consent. An error
// means that the account keeps its state.
func (m *Manager) decide(ctx context.Context, credentials storage.Credentials, current storage.Tokens) (change storage.TokenChange, reason string, err error) {
	reauthorize := storage.TokenChange{
		RequireReauthorization: true,
	}
	if current.RefreshExpiry != nil && !current.RefreshExpiry.After(m.config.Clock.Now()) {
		return reauthorize, "the refresh token has expired", nil
	}
	policy := m.config.Refresh.Retry
	for failures := 1; ; failures++ {
		tokens, err := m.requestRefresh(ctx, credentials, current.Refresh)
		if err == nil {
			change.Tokens = &tokens
			return change, "", nil
		}
		failure := classifyRefresh(err)
		if failure.rejected {
			return reauthorize, failure.reason, nil
		}
		// The pause ends early when all callers stop waiting.
		if !failure.transient || failures >= policy.Attempts || !retry.Pause(ctx, policy.Backoff(failures, m.config.Jitter)) {
			return change, "", fmt.Errorf("%w: %s", ErrRefreshUnavailable, failure.reason)
		}
	}
}

// requestRefresh sends one refresh request.
func (m *Manager) requestRefresh(ctx context.Context, credentials storage.Credentials, refreshToken string) (storage.Tokens, error) {
	// An abandoned request can lose a rotated token, so the request does not
	// follow the cancellation. The client timeout limits it.
	ctx = context.WithValue(context.WithoutCancel(ctx), oauth2.HTTPClient, m.client)
	config := m.oauthConfig(credentials)
	obtained := m.config.Clock.Now()
	// A new source makes one request and caches nothing. The library returns the
	// sent refresh token when the provider returns none (D0031).
	token, err := config.TokenSource(ctx, &oauth2.Token{
		RefreshToken: refreshToken,
	}).Token()
	if err != nil {
		return storage.Tokens{}, err
	}
	return storedTokens(token, obtained)
}

// refreshFailure describes a failed refresh request. Its reason is safe to log:
// it holds no text that the provider chose.
type refreshFailure struct {
	// rejected means that the provider refused the credential or the token.
	rejected bool
	// transient means that a new attempt can help.
	transient bool
	// reason describes the failure.
	reason string
}

func classifyRefresh(err error) refreshFailure {
	var response *oauth2.RetrieveError
	if !errors.As(err, &response) {
		// A transport error, a timeout or an unusable response. The error text
		// can quote the response, so it is not used.
		return refreshFailure{
			transient: true,
			reason:    "no usable response from the token endpoint",
		}
	}
	switch response.ErrorCode {
	case "invalid_grant", "invalid_client", "unauthorized_client":
		return refreshFailure{
			rejected: true,
			reason:   "the provider answered " + response.ErrorCode,
		}
	}
	status := response.Response.StatusCode
	return refreshFailure{
		transient: status >= http.StatusInternalServerError,
		reason:    fmt.Sprintf("the token endpoint answered status %d", status),
	}
}
