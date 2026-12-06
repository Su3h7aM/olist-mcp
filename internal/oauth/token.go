package oauth

import (
	"context"
	"errors"
	"fmt"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Token returns the access token of an account. It refreshes the pair first
// when the access token expires within the configured margin.
//
// The error matches ErrNotAuthorized or ErrReauthorizationRequired when only a
// new consent can give a token, and ErrRefreshUnavailable when a later call can
// succeed.
func (m *Manager) Token(ctx context.Context, accountID string) (_ string, resultErr error) {
	defer func() { resultErr = accountError(resultErr) }()
	state, err := m.activeState(ctx, accountID)
	if err != nil {
		return "", err
	}
	if state.AccessExpiry.After(m.config.Clock.Now().Add(m.config.Refresh.AccessMargin)) {
		return state.Access, nil
	}
	if err := m.refresh(ctx, tokenRef(accountID, state)); err != nil {
		if !errors.Is(err, ErrRefreshUnavailable) {
			return "", err
		}
		state, stateErr := m.activeState(ctx, accountID)
		if stateErr != nil {
			return "", stateErr
		}
		if state.AccessExpiry.After(m.config.Clock.Now()) {
			return state.Access, nil
		}
		return "", err
	}
	// A new pair is usable even when its lifetime is shorter than the margin.
	state, err = m.activeState(ctx, accountID)
	if err != nil {
		return "", err
	}
	if !state.AccessExpiry.After(m.config.Clock.Now()) {
		return "", ErrRefreshUnavailable
	}
	return state.Access, nil
}

// Rejected reports that Olist answered 401 to an access token. It refreshes the
// pair only while that token is still the stored one, so that many rejections
// of one token cause one refresh.
func (m *Manager) Rejected(ctx context.Context, accountID, rejectedToken string) (resultErr error) {
	defer func() { resultErr = accountError(resultErr) }()
	state, err := m.activeState(ctx, accountID)
	if err != nil {
		return err
	}
	if state.Access != rejectedToken {
		return nil
	}
	return m.refresh(ctx, tokenRef(accountID, state))
}

func accountError(err error) error {
	switch {
	case errors.Is(err, ErrNotAuthorized), errors.Is(err, ErrReauthorizationRequired):
		return fmt.Errorf("%w: %w", accounts.ErrNotAuthorized, err)
	case errors.Is(err, ErrRefreshUnavailable):
		return fmt.Errorf("%w: %w", accounts.ErrTemporary, err)
	default:
		return err
	}
}

// activeState returns the token state of an account that can use its tokens.
func (m *Manager) activeState(ctx context.Context, accountID string) (storage.TokenState, error) {
	state, err := m.store.TokenState(ctx, accountID)
	switch {
	case errors.Is(err, storage.ErrNotFound):
		return storage.TokenState{}, ErrNotAuthorized
	case err != nil:
		return storage.TokenState{}, err
	case state.Status == accounts.StatusReauthorizationRequired:
		return storage.TokenState{}, ErrReauthorizationRequired
	case state.Status != accounts.StatusActive:
		return storage.TokenState{}, ErrNotAuthorized
	}
	return state, nil
}

func tokenRef(accountID string, state storage.TokenState) storage.TokenRef {
	return storage.TokenRef{
		AccountID: accountID,
		Version:   state.Version,
	}
}
