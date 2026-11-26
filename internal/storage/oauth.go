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

// ConsumeState deletes a state that is valid at now before returning its
// account and verifier.
func (s *Store) ConsumeState(ctx context.Context, hash []byte, now time.Time) (string, string, error) {
	var id string
	var sealed SealedColumns
	dest := append([]any{&id}, sealed.Destinations()...)
	err := s.pool.QueryRow(ctx, "DELETE FROM oauth_authorization_states WHERE state_hash=$1 AND expires_at > $2 RETURNING account_id::text,verifier_key_id,verifier_nonce,verifier_ciphertext", hash, now).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("consume state: %w", err)
	}
	verifier, err := s.Open(id, FieldPKCEVerifier, sealed)
	return id, string(verifier), err
}

// SaveTokens binds the identity and saves the pair in one transaction.
func (s *Store) SaveTokens(ctx context.Context, id string, identity []byte, token Tokens) error {
	if len(identity) == 0 {
		return errors.New("invalid identity")
	}
	tx, err := s.lockAccount(ctx, id)
	if err != nil {
		return err
	}
	defer rollback(ctx, tx)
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
	if err := s.writeTokens(ctx, tx, id, token); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
