package gateway

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/server"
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

type credentialReader interface {
	CredentialByTokenHash(ctx context.Context, tokenHash [sha256.Size]byte) (storage.AuthenticatedCredential, error)
}

type credentialAuth struct{ store credentialReader }

func (a credentialAuth) Authenticate(ctx context.Context, tokenHash [sha256.Size]byte) (*policy.Credential, error) {
	stored, err := a.store.CredentialByTokenHash(ctx, tokenHash)
	if errors.Is(err, storage.ErrNotFound) {
		return nil, server.ErrCredentialNotFound
	}
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(stored.TokenHash[:], tokenHash[:]) != 1 || stored.Status != storage.CredentialStatusActive {
		return nil, server.ErrCredentialNotFound
	}
	accs := make(map[string]map[catalog.Scope]policy.Grant, len(stored.Accounts))
	for _, slug := range stored.Accounts {
		accs[slug] = make(map[catalog.Scope]policy.Grant)
	}
	for _, grant := range stored.Grants {
		if grants := accs[grant.AccountSlug]; grants != nil {
			grants[grant.Scope] = grant.FixedFilters
		}
	}
	var ratePerMinute int
	if stored.RatePerMinute != nil {
		ratePerMinute = *stored.RatePerMinute
	}
	return &policy.Credential{
		ID:            stored.ID,
		Name:          stored.Name,
		TokenPrefix:   stored.TokenPrefix,
		RatePerMinute: ratePerMinute,
		Accounts:      accs,
	}, nil
}

type accessLogWriter interface {
	InsertAccessLogs(ctx context.Context, entries []storage.AccessLogEntry) error
	PurgeAccessLogs(ctx context.Context, before time.Time) (int64, error)
}

type accessLogStore struct{ store accessLogWriter }

func (a accessLogStore) InsertAccessLogs(ctx context.Context, entries []server.AccessLogEntry) error {
	rows := make([]storage.AccessLogEntry, len(entries))
	for i, e := range entries {
		rows[i] = storage.AccessLogEntry{
			OccurredAt:     e.OccurredAt,
			RequestID:      e.RequestID,
			CredentialID:   e.CredentialID,
			CredentialName: e.CredentialName,
			TokenPrefix:    e.TokenPrefix,
			ClientIP:       e.ClientIP,
			AccountSlug:    e.AccountSlug,
			OperationID:    e.OperationID,
			Method:         e.Method,
			Path:           e.Path,
			QueryString:    e.QueryString,
			FixedFilters:   e.FixedFilters,
			Status:         e.Status,
			ErrorCode:      e.ErrorCode,
			Attempts:       e.Attempts,
			ReadSource:     e.ReadSource,
			ReadThroughs:   e.ReadThroughs,
			DurationMs:     e.DurationMs,
			ResponseBytes:  e.ResponseBytes,
		}
	}
	return a.store.InsertAccessLogs(ctx, rows)
}

func (a accessLogStore) PurgeAccessLogs(ctx context.Context, before time.Time) (int64, error) {
	return a.store.PurgeAccessLogs(ctx, before)
}
