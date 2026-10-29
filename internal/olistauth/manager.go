// Package olistauth maintains one account's OAuth token.
package olistauth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/su3h7am/olist-mcp/internal/tokenstore"
	"golang.org/x/oauth2"
)

// ErrReauthorization means the owner must approve the account again. Callers
// stop the sync cycle on it, because every further request would fail the same way.
var ErrReauthorization = errors.New("account requires reauthorization")

type TokenStore interface {
	Get(context.Context, string) (tokenstore.Token, error)
	Put(context.Context, string, tokenstore.Token) error
}
type Manager struct {
	account     string
	config      oauth2.Config
	store       TokenStore
	mu          sync.Mutex
	needsReauth bool
}

func New(account string, config oauth2.Config, store TokenStore) (*Manager, error) {
	if account == "" || config.ClientID == "" || config.ClientSecret == "" || config.Endpoint.TokenURL == "" || store == nil {
		return nil, errors.New("account, OAuth configuration and token store required")
	}
	return &Manager{account: account, config: config, store: store}, nil
}

// AccessToken serializes refresh for the account and persists the new token
// before returning it. A failed persistence requires reauthorization if the
// provider rotated the refresh token.
func (m *Manager) AccessToken(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.needsReauth {
		return "", ErrReauthorization
	}
	saved, err := m.store.Get(ctx, m.account)
	if err != nil {
		// An account that was never connected has no stored token, which is the
		// same state as a revoked one: the owner has to approve it again. The
		// store error is not passed on, so a sync log line names the action the
		// operator must take rather than a database message.
		return "", ErrReauthorization
	}
	if saved.AccessToken != "" && saved.Expiry.After(time.Now().Add(time.Minute)) {
		return saved.AccessToken, nil
	}
	if saved.RefreshToken == "" {
		return "", ErrReauthorization
	}
	// Mark a refresh in flight before the network call. If the process dies or
	// persistence fails, the next process must require reauthorization.
	guarded, ok := m.store.(interface {
		BeginRefresh(context.Context, string) error
	})
	if !ok {
		return "", errors.New("token store does not support durable refresh")
	}
	if err := guarded.BeginRefresh(ctx, m.account); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("cannot begin token refresh")
	}
	source := m.config.TokenSource(ctx, &oauth2.Token{RefreshToken: saved.RefreshToken, Expiry: time.Unix(1, 0)})
	refreshed, err := source.Token()
	if err != nil {
		var retrieve *oauth2.RetrieveError
		if errors.As(err, &retrieve) && retrieve.ErrorCode == "invalid_grant" {
			m.needsReauth = true
			return "", ErrReauthorization
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("Olist token refresh failed")
	}
	if refreshed.AccessToken == "" || refreshed.RefreshToken == "" {
		return "", errors.New("provider returned incomplete token")
	}
	if err = m.store.Put(ctx, m.account, tokenstore.Token{AccessToken: refreshed.AccessToken, RefreshToken: refreshed.RefreshToken, Expiry: refreshed.Expiry}); err != nil {
		m.needsReauth = true
		return "", fmt.Errorf("failed to persist refreshed token; %w", ErrReauthorization)
	}
	return refreshed.AccessToken, nil
}
