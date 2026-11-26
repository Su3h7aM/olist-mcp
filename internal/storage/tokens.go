package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

const (
	// accountLockSpace separates the account advisory locks from other
	// advisory locks of the database.
	accountLockSpace int32 = 7224
	// persistTimeout limits the writes that do not follow the cancellation of
	// the caller.
	persistTimeout = 10 * time.Second
)

// Tokens holds an OAuth token pair and its expiry times.
type Tokens struct {
	// Access is the access token.
	Access string
	// Refresh is the refresh token.
	Refresh string
	// AccessExpiry is the access token expiry.
	AccessExpiry time.Time
	// RefreshExpiry is the optional refresh token expiry.
	RefreshExpiry *time.Time
	// ObtainedAt is when the token pair was obtained.
	ObtainedAt time.Time
}

// TokenState is the stored token pair of an account and the account status.
type TokenState struct {
	// Tokens is the stored pair.
	Tokens
	// Status is the account authorization state.
	Status accounts.Status
	// Version increases with each write of the pair.
	Version int64
}

// TokenRef names one version of the token pair of an account.
type TokenRef struct {
	// AccountID is the account UUID.
	AccountID string
	// Version is the version of the pair.
	Version int64
}

// TokenChange is the result of a locked token update. The zero value keeps the
// stored state.
type TokenChange struct {
	// Tokens replaces the stored pair when it is not nil.
	Tokens *Tokens
	// RequireReauthorization marks an active account as needing a new consent.
	RequireReauthorization bool
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// TokenState returns the stored token pair without a lock.
func (s *Store) TokenState(ctx context.Context, accountID string) (TokenState, error) {
	return s.tokenState(ctx, s.pool, accountID)
}

func (s *Store) tokenState(ctx context.Context, db rowQuerier, accountID string) (TokenState, error) {
	var state TokenState
	var access, refresh SealedColumns
	dest := append(access.Destinations(), refresh.Destinations()...)
	dest = append(dest, &state.AccessExpiry, &state.RefreshExpiry, &state.ObtainedAt, &state.Version, &state.Status)
	err := db.QueryRow(ctx, "SELECT t.access_key_id,t.access_nonce,t.access_ciphertext,t.refresh_key_id,t.refresh_nonce,t.refresh_ciphertext,t.access_expires_at,t.refresh_expires_at,t.obtained_at,t.version,a.status FROM accounts a JOIN oauth_tokens t ON t.account_id=a.id WHERE a.id=$1", accountID).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return TokenState{}, ErrNotFound
	}
	if err != nil {
		return TokenState{}, fmt.Errorf("read tokens: %w", err)
	}
	plain, err := s.Open(accountID, FieldAccessToken, access)
	if err != nil {
		return TokenState{}, err
	}
	state.Access = string(plain)
	plain, err = s.Open(accountID, FieldRefreshToken, refresh)
	if err != nil {
		return TokenState{}, err
	}
	state.Refresh = string(plain)
	return state, nil
}

// UpdateTokens runs update with the current token state while it holds the lock
// of the account across all gateway instances, and stores the returned change
// in the same transaction. An error of update stores nothing. The change is
// stored even when ctx ends after update starts, because the provider may
// already have replaced the old pair.
func (s *Store) UpdateTokens(ctx context.Context, accountID string, update func(current TokenState) (TokenChange, error)) error {
	tx, err := s.lockAccount(ctx, accountID)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
	current, err := s.tokenState(ctx, tx, accountID)
	if err != nil {
		return err
	}
	change, err := update(current)
	if err != nil {
		return err
	}
	ctx, cancel := persistContext(ctx)
	defer cancel()
	if change.Tokens != nil {
		if err := s.writeTokens(ctx, tx, accountID, *change.Tokens); err != nil {
			return err
		}
	}
	if change.RequireReauthorization {
		ref := TokenRef{
			AccountID: accountID,
			Version:   current.Version,
		}
		if _, err := requireReauthorization(ctx, tx, ref); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tokens: %w", err)
	}
	return nil
}

// RequireReauthorization marks an active account as needing a new consent, if
// ref is still its token pair. It reports whether it marked the account. It
// does not follow the cancellation of ctx.
func (s *Store) RequireReauthorization(ctx context.Context, ref TokenRef) (bool, error) {
	ctx, cancel := persistContext(ctx)
	defer cancel()
	tx, err := s.lockAccount(ctx, ref.AccountID)
	if err != nil {
		return false, err
	}
	defer rollback(ctx, tx)
	marked, err := requireReauthorization(ctx, tx, ref)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit account status: %w", err)
	}
	return marked, nil
}

// RefreshCandidates lists the active accounts whose refresh token expires at or
// before expiringBy. For a token without a known expiry, it lists the accounts
// that obtained it at or before obtainedBy. The oldest pairs come first.
func (s *Store) RefreshCandidates(ctx context.Context, expiringBy, obtainedBy time.Time) ([]TokenRef, error) {
	rows, err := s.pool.Query(ctx, "SELECT a.id::text,t.version FROM accounts a JOIN oauth_tokens t ON t.account_id=a.id WHERE a.status=$1 AND (t.refresh_expires_at <= $2 OR (t.refresh_expires_at IS NULL AND t.obtained_at <= $3)) ORDER BY t.obtained_at,a.id", accounts.StatusActive, expiringBy, obtainedBy)
	if err != nil {
		return nil, fmt.Errorf("list refresh candidates: %w", err)
	}
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[TokenRef])
	if err != nil {
		return nil, fmt.Errorf("read refresh candidates: %w", err)
	}
	return refs, nil
}

// lockAccount starts a transaction that holds the token lock of one account
// until it ends. All writers of a token pair take this lock first.
func (s *Store) lockAccount(ctx context.Context, accountID string) (pgx.Tx, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin token transaction: %w", err)
	}
	// A refresh keeps the transaction idle while the provider answers. A server
	// timeout must not end it then: the new pair would be lost.
	_, err = tx.Exec(ctx, "SET LOCAL idle_in_transaction_session_timeout = 0")
	if err == nil {
		_, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, hashtext($2))", accountLockSpace, accountID)
	}
	if err != nil {
		rollback(ctx, tx)
		return nil, fmt.Errorf("lock account tokens: %w", err)
	}
	return tx, nil
}

func (s *Store) writeTokens(ctx context.Context, tx pgx.Tx, accountID string, token Tokens) error {
	if token.Access == "" || token.Refresh == "" || token.AccessExpiry.IsZero() {
		return errors.New("invalid tokens")
	}
	access, err := s.Seal(accountID, FieldAccessToken, []byte(token.Access))
	if err != nil {
		return err
	}
	refresh, err := s.Seal(accountID, FieldRefreshToken, []byte(token.Refresh))
	if err != nil {
		return err
	}
	args := append([]any{accountID}, access.Values()...)
	args = append(args, refresh.Values()...)
	args = append(args, token.AccessExpiry, token.RefreshExpiry, token.ObtainedAt)
	_, err = tx.Exec(ctx, `INSERT INTO oauth_tokens(account_id,access_key_id,access_nonce,access_ciphertext,refresh_key_id,refresh_nonce,refresh_ciphertext,access_expires_at,refresh_expires_at,obtained_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(account_id) DO UPDATE SET access_key_id=excluded.access_key_id,access_nonce=excluded.access_nonce,access_ciphertext=excluded.access_ciphertext,refresh_key_id=excluded.refresh_key_id,refresh_nonce=excluded.refresh_nonce,refresh_ciphertext=excluded.refresh_ciphertext,access_expires_at=excluded.access_expires_at,refresh_expires_at=excluded.refresh_expires_at,obtained_at=excluded.obtained_at,version=oauth_tokens.version+1,updated_at=now()`, args...)
	if err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	return nil
}

func requireReauthorization(ctx context.Context, tx pgx.Tx, ref TokenRef) (bool, error) {
	tag, err := tx.Exec(ctx, "UPDATE accounts SET status=$1,updated_at=now() WHERE id=$2 AND status=$3 AND EXISTS (SELECT 1 FROM oauth_tokens WHERE account_id=$2 AND version=$4)", accounts.StatusReauthorizationRequired, ref.AccountID, accounts.StatusActive, ref.Version)
	if err != nil {
		return false, fmt.Errorf("require reauthorization: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func persistContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), persistTimeout)
}

// rollback ends a transaction that was not committed. After a commit it does
// nothing.
func rollback(ctx context.Context, tx pgx.Tx) {
	ctx, cancel := persistContext(ctx)
	defer cancel()
	// A failed rollback closes the connection, which also releases the locks.
	_ = tx.Rollback(ctx)
}
