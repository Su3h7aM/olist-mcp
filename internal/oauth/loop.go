package oauth

import (
	"context"
	"errors"
	"time"
)

const (
	// refreshTokenLifetime is the lifetime of an Olist refresh token (D0031). It
	// applies when the provider gives no value.
	refreshTokenLifetime = 24 * time.Hour
	// loopRefreshTimeout limits the wait of the loop for one account, so that
	// one account cannot hold back the others.
	loopRefreshTimeout = time.Minute
)

// RunRefreshLoop keeps the pairs of idle accounts alive: now and after each
// interval, it refreshes the active accounts whose refresh deadline is near. It
// returns when ctx ends. A request that the provider is answering then still
// finishes and is stored; closing the database pool waits for it.
func (m *Manager) RunRefreshLoop(ctx context.Context) {
	if err := m.config.Refresh.Validate(); err != nil {
		m.config.Logger.Error("token refresh loop not started", "error", err)
		return
	}
	ticker := time.NewTicker(m.config.Refresh.Interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		m.refreshDue(ctx)
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

// refreshDue refreshes each account with a near refresh deadline once.
func (m *Manager) refreshDue(ctx context.Context) {
	horizon := m.config.Clock.Now().Add(m.config.Refresh.DeadlineMargin)
	due, err := m.store.RefreshCandidates(ctx, horizon, horizon.Add(-refreshTokenLifetime))
	if err != nil {
		if ctx.Err() == nil {
			m.config.Logger.Error("cannot list the accounts to refresh", "error", err)
		}
		return
	}
	for _, account := range due {
		if ctx.Err() != nil {
			return
		}
		accountCtx, cancel := context.WithTimeout(ctx, loopRefreshTimeout)
		// refresh logs the failures of the account. The next pass tries again.
		if err := m.refresh(accountCtx, account); errors.Is(err, context.DeadlineExceeded) {
			m.config.Logger.Warn("token refresh did not finish in time", "account_id", account.AccountID)
		}
		cancel()
	}
}
