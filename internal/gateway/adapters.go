package gateway

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

// Authorizer is the part of the OAuth manager that the serving process uses.
type Authorizer interface {
	Token(ctx context.Context, accountID string) (string, error)
	Rejected(ctx context.Context, accountID, rejectedToken string) error
	Callback(w http.ResponseWriter, r *http.Request)
}

// The adapters below translate the errors of the storage and of OAuth into the
// errors that the proxy understands (D0037). They keep the original error for
// the log.

type accountReader interface {
	AccountBySlug(ctx context.Context, slug string) (accounts.Account, error)
}

type accountLookup struct{ store accountReader }

func (a accountLookup) BySlug(ctx context.Context, slug string) (accounts.Account, error) {
	account, err := a.store.AccountBySlug(ctx, slug)
	if errors.Is(err, storage.ErrNotFound) {
		err = fmt.Errorf("%w: %w", proxy.ErrAccountNotFound, err)
	}
	return account, err
}

type tokenSource struct{ authorizer Authorizer }

func (t tokenSource) Token(ctx context.Context, accountID string) (string, error) {
	token, err := t.authorizer.Token(ctx, accountID)
	return token, tokenError(err)
}

func (t tokenSource) Rejected(ctx context.Context, accountID, token string) error {
	return tokenError(t.authorizer.Rejected(ctx, accountID, token))
}

func tokenError(err error) error {
	if errors.Is(err, oauth.ErrNotAuthorized) || errors.Is(err, oauth.ErrReauthorizationRequired) {
		return fmt.Errorf("%w: %w", proxy.ErrNotAuthorized, err)
	}
	if errors.Is(err, oauth.ErrRefreshUnavailable) {
		return fmt.Errorf("%w: %w", proxy.ErrTemporary, err)
	}
	return err
}
