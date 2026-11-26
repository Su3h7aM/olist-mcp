package storage

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/jackc/pgx/v5"
)

// ErrNotFound indicates that an account, state or token does not exist.
var ErrNotFound = errors.New("not found")

// ErrIdentityMismatch indicates that consent belongs to another company.
var ErrIdentityMismatch = errors.New("account identity does not match")

// Credentials holds an account and its OAuth client credentials.
type Credentials struct {
	// Account is the registered account.
	Account accounts.Account
	// ClientID is the OAuth client ID.
	ClientID string
	// Secret is the OAuth client secret.
	Secret string
}

// CredentialsBySlug returns the credentials for a non-disabled account.
func (s *Store) CredentialsBySlug(ctx context.Context, slug string) (Credentials, error) {
	if err := accounts.ValidateSlug(slug); err != nil {
		return Credentials{}, err
	}
	return s.credentials(ctx, "a.slug=$1", slug)
}

// CredentialsByID returns the credentials for a non-disabled account.
func (s *Store) CredentialsByID(ctx context.Context, id string) (Credentials, error) {
	return s.credentials(ctx, "a.id=$1", id)
}

func (s *Store) credentials(ctx context.Context, where, value string) (Credentials, error) {
	var c Credentials
	var sealed SealedColumns
	dest := []any{&c.Account.ID, &c.Account.Slug, &c.Account.Name, &c.Account.Status, &c.ClientID}
	dest = append(dest, sealed.Destinations()...)
	err := s.pool.QueryRow(ctx, "SELECT a.id::text,a.slug,a.name,a.status,c.client_id,c.secret_key_id,c.secret_nonce,c.secret_ciphertext FROM accounts a JOIN client_credentials c ON c.account_id=a.id WHERE "+where+" AND a.status <> 'disabled'", value).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return Credentials{}, ErrNotFound
	}
	if err != nil {
		return Credentials{}, fmt.Errorf("read credentials: %w", err)
	}
	secret, err := s.Open(c.Account.ID, FieldClientSecret, sealed)
	if err != nil {
		return Credentials{}, err
	}
	c.Secret = string(secret)
	return c, nil
}

// SaveState stores the hash and sealed verifier for one authorization attempt.
func (s *Store) SaveState(ctx context.Context, hash []byte, accountID, verifier string, expiry time.Time) error {
	sealed, err := s.Seal(accountID, FieldPKCEVerifier, []byte(verifier))
	if err != nil {
		return err
	}
	args := append([]any{hash, accountID}, sealed.Values()...)
	args = append(args, expiry)
	_, err = s.pool.Exec(ctx, "INSERT INTO oauth_authorization_states(state_hash,account_id,verifier_key_id,verifier_nonce,verifier_ciphertext,expires_at) VALUES($1,$2,$3,$4,$5,$6)", args...)
	if err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}

// ConsumeState deletes a valid state before returning its account and verifier.
func (s *Store) ConsumeState(ctx context.Context, hash []byte) (string, string, error) {
	var id string
	var sealed SealedColumns
	dest := append([]any{&id}, sealed.Destinations()...)
	err := s.pool.QueryRow(ctx, "DELETE FROM oauth_authorization_states WHERE state_hash=$1 AND expires_at > now() RETURNING account_id::text,verifier_key_id,verifier_nonce,verifier_ciphertext", hash).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("consume state: %w", err)
	}
	verifier, err := s.Open(id, FieldPKCEVerifier, sealed)
	return id, string(verifier), err
}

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

// SaveTokens binds the identity and saves the pair in one transaction.
func (s *Store) SaveTokens(ctx context.Context, id string, identity []byte, token Tokens) error {
	if len(identity) == 0 || token.Access == "" || token.Refresh == "" || token.AccessExpiry.IsZero() {
		return errors.New("invalid identity or tokens")
	}
	access, err := s.Seal(id, FieldAccessToken, []byte(token.Access))
	if err != nil {
		return err
	}
	refresh, err := s.Seal(id, FieldRefreshToken, []byte(token.Refresh))
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var keyID *string
	var existing SealedColumns
	err = tx.QueryRow(ctx, "SELECT identity_key_id,identity_nonce,identity_ciphertext FROM accounts WHERE id=$1 AND status <> 'disabled' FOR UPDATE", id).Scan(&keyID, &existing.Nonce, &existing.Ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock account: %w", err)
	}
	if keyID != nil {
		existing.KeyID = *keyID
		plain, err := s.Open(id, FieldIdentity, existing)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(plain, identity) != 1 {
			return ErrIdentityMismatch
		}
	} else {
		existing, err = s.Seal(id, FieldIdentity, identity)
		if err != nil {
			return err
		}
	}
	args := append([]any{id}, existing.Values()...)
	_, err = tx.Exec(ctx, "UPDATE accounts SET identity_key_id=$2,identity_nonce=$3,identity_ciphertext=$4,status='active',updated_at=now() WHERE id=$1", args...)
	if err != nil {
		return fmt.Errorf("bind identity: %w", err)
	}
	args = append([]any{id}, access.Values()...)
	args = append(args, refresh.Values()...)
	args = append(args, token.AccessExpiry, token.RefreshExpiry, token.ObtainedAt)
	_, err = tx.Exec(ctx, `INSERT INTO oauth_tokens(account_id,access_key_id,access_nonce,access_ciphertext,refresh_key_id,refresh_nonce,refresh_ciphertext,access_expires_at,refresh_expires_at,obtained_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT(account_id) DO UPDATE SET access_key_id=excluded.access_key_id,access_nonce=excluded.access_nonce,access_ciphertext=excluded.access_ciphertext,refresh_key_id=excluded.refresh_key_id,refresh_nonce=excluded.refresh_nonce,refresh_ciphertext=excluded.refresh_ciphertext,access_expires_at=excluded.access_expires_at,refresh_expires_at=excluded.refresh_expires_at,obtained_at=excluded.obtained_at,version=oauth_tokens.version+1,updated_at=now()`, args...)
	if err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	return tx.Commit(ctx)
}

// AccessToken returns the sealed access token, expiry and account status.
func (s *Store) AccessToken(ctx context.Context, id string) (string, time.Time, accounts.Status, error) {
	var sealed SealedColumns
	var expiry time.Time
	var status accounts.Status
	dest := append(sealed.Destinations(), &expiry, &status)
	err := s.pool.QueryRow(ctx, "SELECT t.access_key_id,t.access_nonce,t.access_ciphertext,t.access_expires_at,a.status FROM accounts a JOIN oauth_tokens t ON t.account_id=a.id WHERE a.id=$1", id).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", expiry, status, ErrNotFound
	}
	if err != nil {
		return "", expiry, status, fmt.Errorf("read token: %w", err)
	}
	token, err := s.Open(id, FieldAccessToken, sealed)
	return string(token), expiry, status, err
}
