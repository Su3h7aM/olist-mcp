package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
)

var ErrSlugExists = errors.New("slug already exists")

// ErrAccountAuthorized refuses to delete an account that was authorized once:
// its company binding and tokens are history that only disabling keeps.
var ErrAccountAuthorized = errors.New("account was authorized")

const disableAccount = `UPDATE accounts SET status='disabled', updated_at=now() WHERE slug=$1 RETURNING id::text`

const enableAccount = `UPDATE accounts a SET status=CASE
  WHEN NOT EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.account_id=a.id) THEN 'pending_authorization'
  WHEN EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.account_id=a.id AND (t.refresh_expires_at IS NULL OR t.refresh_expires_at > now())) THEN 'active'
  ELSE 'reauthorization_required' END, updated_at=now()
 WHERE a.slug=$1 AND a.status='disabled' RETURNING a.id::text`

type AccountSummary struct {
	accounts.Account
	// Budget is the weekly share of the account. It is nil when the account
	// uses the default share.
	Budget        *accounts.Schedule
	AccessExpiry  *time.Time
	RefreshExpiry *time.Time
	// ClientID is the OAuth client ID; it is not a secret.
	ClientID string
	// HasTokens is true while the account holds OAuth tokens.
	HasTokens bool
	// Authorized is true when the account was bound to a company once.
	Authorized bool
	// Failure and FailedAt describe the last failed authorization since the
	// last success or credentials change. Failure is empty when there is none.
	Failure  accounts.Failure
	FailedAt *time.Time
	// CredentialsUnverified is true when the client credentials of an
	// authorized account changed and no authorization has used them yet.
	CredentialsUnverified bool
}

func (s *Store) AccountSummaries(ctx context.Context) ([]AccountSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT a.id::text,a.slug,a.name,a.status,t.access_expires_at,t.refresh_expires_at,
 t.account_id IS NOT NULL,a.identity_key_id IS NOT NULL OR t.account_id IS NOT NULL,coalesce(a.authorization_failure,''),a.authorization_failed_at,coalesce(c.client_id,''),a.credentials_unverified,
 a.budget_schedule
 FROM accounts a LEFT JOIN oauth_tokens t ON t.account_id=a.id LEFT JOIN client_credentials c ON c.account_id=a.id ORDER BY a.slug`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AccountSummary, error) {
		var summary AccountSummary
		var schedule []byte
		err := row.Scan(&summary.ID, &summary.Slug, &summary.Name, &summary.Status, &summary.AccessExpiry, &summary.RefreshExpiry,
			&summary.HasTokens, &summary.Authorized, &summary.Failure, &summary.FailedAt, &summary.ClientID, &summary.CredentialsUnverified,
			&schedule)
		if err == nil && schedule != nil {
			summary.Budget, err = accounts.ParseSchedule(schedule)
			if err != nil {
				err = fmt.Errorf("budget schedule of account %s: %w", summary.Slug, err)
			}
		}
		return summary, err
	})
}

func (s *Store) RenameAccount(ctx context.Context, slug, name string, event AuditEvent) error {
	_, err := s.updateAccount(ctx, event, `UPDATE accounts SET name=$2,updated_at=now() WHERE slug=$1 RETURNING id::text`, slug, name)
	return err
}

// UpdateBudgetSchedule replaces the weekly budget share of an account. A
// nil schedule means the default share. It refuses a schedule that is not
// valid, so no write path stores one.
func (s *Store) UpdateBudgetSchedule(ctx context.Context, slug string, schedule *accounts.Schedule, event AuditEvent) (string, error) {
	if err := schedule.Validate(); err != nil {
		return "", fmt.Errorf("budget schedule: %w", err)
	}
	var stored any
	if !schedule.UsesDefault() {
		data, err := json.Marshal(schedule)
		if err != nil {
			return "", err
		}
		stored = string(data)
	}
	return s.updateAccount(ctx, event, `UPDATE accounts SET budget_schedule=$2::jsonb,updated_at=now() WHERE slug=$1 RETURNING id::text`, slug, stored)
}

func (s *Store) DisableAccount(ctx context.Context, slug string, event AuditEvent) error {
	_, err := s.updateAccount(ctx, event, disableAccount, slug)
	return err
}

// EnableAccount takes a disabled account back into use. The account is active
// again when it has a refresh token that has not expired; otherwise it needs
// a new authorization. The error is ErrNotFound when no disabled account has
// the slug.
func (s *Store) EnableAccount(ctx context.Context, slug string, event AuditEvent) error {
	_, err := s.updateAccount(ctx, event, enableAccount, slug)
	return err
}

// UpdateClientCredentials replaces the client ID and, when secret is not
// empty, the sealed client secret of an account, and clears its last
// authorization failure. An authorized account is marked unverified until the
// next successful authorization. Tokens stay: a
// rotated secret of the same Olist app keeps them valid. The error is
// ErrNotFound when no account has the slug.
func (s *Store) UpdateClientCredentials(ctx context.Context, slug, clientID string, secret []byte, event AuditEvent) error {
	if s.keys == nil {
		return errors.New("keyring is required")
	}
	return s.audited(ctx, event, func(tx pgx.Tx, audit *AuditEvent) error {
		// Only an account that was authorized has credentials that Olist
		// accepted; for the others there is nothing to verify again.
		err := noRows(tx.QueryRow(ctx, `UPDATE accounts a SET authorization_failure=NULL,authorization_failed_at=NULL,updated_at=now(),
 credentials_unverified=(a.identity_key_id IS NOT NULL OR EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.account_id=a.id))
 WHERE a.slug=$1 RETURNING a.id::text`, slug).Scan(&audit.Target))
		if err != nil {
			return err
		}
		if len(secret) == 0 {
			_, err = tx.Exec(ctx, "UPDATE client_credentials SET client_id=$2 WHERE account_id=$1", audit.Target, clientID)
			return err
		}
		sealed, err := s.Seal(audit.Target, FieldClientSecret, secret)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE client_credentials SET client_id=$2,secret_key_id=$3,secret_nonce=$4,secret_ciphertext=$5 WHERE account_id=$1",
			append([]any{audit.Target, clientID}, sealed.Values()...)...)
		return err
	})
}

// DeleteAccount removes an account that was never authorized, with its client
// credentials and pending authorization states. The error is
// ErrAccountAuthorized when the account was authorized once, and ErrNotFound
// when no account has the slug.
func (s *Store) DeleteAccount(ctx context.Context, slug string, event AuditEvent) error {
	return s.audited(ctx, event, func(tx pgx.Tx, audit *AuditEvent) error {
		var authorized bool
		err := noRows(tx.QueryRow(ctx, `SELECT id::text,identity_key_id IS NOT NULL OR EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.account_id=accounts.id)
 FROM accounts WHERE slug=$1 FOR UPDATE`, slug).Scan(&audit.Target, &authorized))
		if err != nil {
			return err
		}
		if authorized {
			return ErrAccountAuthorized
		}
		for _, query := range []string{
			"DELETE FROM oauth_authorization_states WHERE account_id=$1",
			"DELETE FROM client_credentials WHERE account_id=$1",
			"DELETE FROM accounts WHERE id=$1",
		} {
			if _, err := tx.Exec(ctx, query, audit.Target); err != nil {
				return err
			}
		}
		return nil
	})
}

// RecordAuthorizationFailure keeps the reason of a failed authorization until
// the next success or credentials change. It writes the audit event too when
// the event names an actor.
func (s *Store) RecordAuthorizationFailure(ctx context.Context, accountID string, failure accounts.Failure, event AuditEvent) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE accounts SET authorization_failure=$2,authorization_failed_at=now() WHERE id=$1`, accountID, string(failure))
		if err != nil || event.ActorID == "" {
			return err
		}
		event.Target = accountID
		return writeAudit(ctx, tx, event)
	})
}

func (s *Store) updateAccount(ctx context.Context, event AuditEvent, query string, args ...any) (string, error) {
	var accountID string
	err := s.audited(ctx, event, func(tx pgx.Tx, audit *AuditEvent) error {
		if err := noRows(tx.QueryRow(ctx, query, args...).Scan(&accountID)); err != nil {
			return err
		}
		audit.Target = accountID
		return nil
	})
	if err != nil {
		return "", err
	}
	return accountID, nil
}

// AccountBySlug returns the account with the slug, in any status. It reads the
// accounts table only and opens no secret. The error is ErrNotFound when no
// account has the slug.
func (s *Store) AccountBySlug(ctx context.Context, slug string) (accounts.Account, error) {
	var a accounts.Account
	err := s.pool.QueryRow(ctx, "SELECT id::text,slug,name,status FROM accounts WHERE slug=$1", slug).Scan(&a.ID, &a.Slug, &a.Name, &a.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return accounts.Account{}, fmt.Errorf("%w: %w", accounts.ErrNotFound, ErrNotFound)
	}
	if err != nil {
		return accounts.Account{}, fmt.Errorf("read account: %w", err)
	}
	return a, nil
}
