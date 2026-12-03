package storage

import (
	"context"
	"crypto/sha256"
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

type AuthorizationActor struct {
	SessionHash      []byte
	BrowserNonceHash []byte
	Event            AuditEvent
}

type AuthorizationState struct {
	AccountID   string
	Verifier    string
	ActorID     string
	SessionHash []byte
}

// SaveState stores the hash and sealed verifier for one authorization attempt.
func (s *Store) SaveState(ctx context.Context, hash []byte, accountID, verifier string, expiry time.Time, actor *AuthorizationActor) error {
	sealed, err := s.Seal(accountID, FieldPKCEVerifier, []byte(verifier))
	if err != nil {
		return err
	}
	args := append([]any{hash, accountID}, sealed.Values()...)
	args = append(args, expiry)
	const insert = `INSERT INTO oauth_authorization_states(state_hash,account_id,verifier_key_id,verifier_nonce,verifier_ciphertext,expires_at,dashboard_session_hash,browser_nonce_hash)`
	if actor != nil {
		return s.audited(ctx, actor.Event, func(tx pgx.Tx, audit *AuditEvent) error {
			args = append(args, actor.BrowserNonceHash, actor.SessionHash, actor.Event.ActorID)
			return noRows(tx.QueryRow(ctx, insert+`
 SELECT $1,$2,$3,$4,$5,$6,session_hash,$7 FROM dashboard_sessions
 WHERE session_hash=$8 AND user_id=$9 AND expires_at > now() AND idle_expires_at > now()
 RETURNING account_id::text`, args...).Scan(&audit.Target))
		})
	}
	_, err = s.pool.Exec(ctx, insert+` VALUES($1,$2,$3,$4,$5,$6,NULL,NULL)`, args...)
	if err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}

// ConsumeState verifies and deletes a state that is valid at now before
// returning its account and verifier. For dashboard-initiated states, the
// browser nonce hash must match in constant time; a mismatch leaves the state
// unconsumed.
func (s *Store) ConsumeState(ctx context.Context, hash, browserNonceHash []byte, now time.Time) (AuthorizationState, error) {
	var state AuthorizationState
	var storedNonceHash []byte
	var sealed SealedColumns
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return state, fmt.Errorf("consume state: %w", err)
	}
	defer rollback(ctx, tx)
	dest := append([]any{&state.AccountID, &state.ActorID, &state.SessionHash, &storedNonceHash}, sealed.Destinations()...)
	err = tx.QueryRow(ctx, `SELECT account_id::text,
 COALESCE((SELECT user_id::text FROM dashboard_sessions WHERE session_hash=state.dashboard_session_hash AND expires_at > $2 AND idle_expires_at > $2),''),
 dashboard_session_hash,browser_nonce_hash,verifier_key_id,verifier_nonce,verifier_ciphertext
 FROM oauth_authorization_states state
 WHERE state_hash=$1 AND expires_at > $2 AND (
   dashboard_session_hash IS NULL OR EXISTS (
     SELECT 1 FROM dashboard_sessions WHERE session_hash=state.dashboard_session_hash AND expires_at > $2 AND idle_expires_at > $2
   )
 )
 FOR UPDATE`, hash, now).Scan(dest...)
	if errors.Is(err, pgx.ErrNoRows) {
		return AuthorizationState{}, ErrNotFound
	}
	if err != nil {
		return AuthorizationState{}, fmt.Errorf("consume state: %w", err)
	}
	if len(state.SessionHash) > 0 || len(storedNonceHash) > 0 {
		if len(storedNonceHash) != sha256.Size || len(browserNonceHash) != sha256.Size || subtle.ConstantTimeCompare(storedNonceHash, browserNonceHash) != 1 {
			return AuthorizationState{}, ErrNotFound
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM oauth_authorization_states WHERE state_hash=$1`, hash); err != nil {
		return AuthorizationState{}, fmt.Errorf("consume state: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return AuthorizationState{}, fmt.Errorf("consume state: %w", err)
	}
	verifier, err := s.Open(state.AccountID, FieldPKCEVerifier, sealed)
	state.Verifier = string(verifier)
	return state, err
}

// SaveTokens saves the token pair and activates the account in one
// transaction. The company identity is optional (D0087): a given one binds the
// account at its first use and must match later ones, and without one a stored
// identity stays as it is.
func (s *Store) SaveTokens(ctx context.Context, id string, identity []byte, token Tokens, actors ...AuthorizationActor) error {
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
	switch {
	case len(identity) == 0:
	case keyID == nil:
		if err := s.bindIdentity(ctx, tx, id, identity); err != nil {
			return err
		}
	default:
		existing.KeyID = *keyID
		plain, err := s.Open(id, FieldIdentity, existing)
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(plain, identity) != 1 {
			return ErrIdentityMismatch
		}
	}
	_, err = tx.Exec(ctx, "UPDATE accounts SET status='active',authorization_failure=NULL,authorization_failed_at=NULL,credentials_unverified=false,updated_at=now() WHERE id=$1", id)
	if err != nil {
		return fmt.Errorf("activate account: %w", err)
	}
	if err := s.writeTokens(ctx, tx, id, token); err != nil {
		return err
	}
	for _, actor := range actors {
		var userID string
		err := tx.QueryRow(ctx, `SELECT user_id::text FROM dashboard_sessions
 WHERE session_hash=$1 AND user_id=$2 AND expires_at > now() AND idle_expires_at > now() FOR SHARE`, actor.SessionHash, actor.Event.ActorID).Scan(&userID)
		if err != nil {
			return noRows(err)
		}
		if err := writeAudit(ctx, tx, actor.Event); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) bindIdentity(ctx context.Context, tx pgx.Tx, accountID string, identity []byte) error {
	sealed, err := s.Seal(accountID, FieldIdentity, identity)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE accounts SET identity_key_id=$2,identity_nonce=$3,identity_ciphertext=$4 WHERE id=$1",
		append([]any{accountID}, sealed.Values()...)...)
	if err != nil {
		return fmt.Errorf("bind identity: %w", err)
	}
	return nil
}
