package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Credential status values stored in the credentials table.
const (
	CredentialStatusActive  = "active"
	CredentialStatusRevoked = "revoked"
)

// OperationGrant is one catalog operation granted to a credential, with its
// optional fixed query filters.
type OperationGrant struct {
	AccountSlug  string
	OperationID  string
	Method       string
	FixedFilters map[string][]string
}

// Credential is a caller credential with its granted accounts and operations.
// It never holds a plaintext token.
type Credential struct {
	ID            string
	Name          string
	TokenPrefix   string
	Status        string
	RatePerMinute *int
	Accounts      []string
	Operations    []OperationGrant
	CreatedAt     time.Time
	UpdatedAt     time.Time
	RevokedAt     *time.Time
}

// AuthenticatedCredential holds a credential and its stored SHA-256 digest for
// constant-time verification during authentication.
type AuthenticatedCredential struct {
	Credential
	TokenHash [sha256.Size]byte
}

// CreateCredential inserts an active credential with its token prefix and
// SHA-256 token hash.
func (s *Store) CreateCredential(ctx context.Context, name, tokenPrefix string, tokenHash [sha256.Size]byte) (Credential, error) {
	if name == "" || tokenPrefix == "" {
		return Credential{}, errors.New("storage: credential name and token prefix are required")
	}
	var c Credential
	err := s.pool.QueryRow(ctx,
		`INSERT INTO credentials (name, token_prefix, token_hash)
		 VALUES ($1, $2, $3)
		 RETURNING id::text, name, token_prefix, status, rate_per_minute, created_at, updated_at, revoked_at`,
		name, tokenPrefix, tokenHash[:],
	).Scan(&c.ID, &c.Name, &c.TokenPrefix, &c.Status, &c.RatePerMinute, &c.CreatedAt, &c.UpdatedAt, &c.RevokedAt)
	if err != nil {
		return Credential{}, fmt.Errorf("insert credential: %w", err)
	}
	return c, nil
}

// CredentialByTokenHash returns the credential that matches tokenHash, along
// with its granted accounts, granted operations, and stored hash digest. The
// error is ErrNotFound when no credential matches.
func (s *Store) CredentialByTokenHash(ctx context.Context, tokenHash [sha256.Size]byte) (AuthenticatedCredential, error) {
	var out AuthenticatedCredential
	var rawHash []byte
	row := s.pool.QueryRow(ctx,
		"SELECT "+credentialColumns+", token_hash FROM credentials c WHERE token_hash = $1",
		tokenHash[:],
	)
	err := scanCredential(row, &out.Credential, &rawHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return AuthenticatedCredential{}, ErrNotFound
	}
	if err != nil {
		return AuthenticatedCredential{}, fmt.Errorf("read credential by hash: %w", err)
	}
	if len(rawHash) != sha256.Size {
		return AuthenticatedCredential{}, errors.New("storage: invalid stored token hash length")
	}
	copy(out.TokenHash[:], rawHash)
	return out, nil
}

// GetCredential returns one credential with its grants, without its token hash.
func (s *Store) GetCredential(ctx context.Context, id string) (Credential, error) {
	var c Credential
	row := s.pool.QueryRow(ctx,
		"SELECT "+credentialColumns+" FROM credentials c WHERE id = $1",
		id,
	)
	err := scanCredential(row, &c)
	if errors.Is(err, pgx.ErrNoRows) || isInvalidUUID(err) {
		return Credential{}, ErrNotFound
	}
	if err != nil {
		return Credential{}, fmt.Errorf("read credential: %w", err)
	}
	return c, nil
}

// ListCredentials returns all credentials ordered by creation time and name,
// with their granted accounts and operations.
func (s *Store) ListCredentials(ctx context.Context) ([]Credential, error) {
	rows, err := s.pool.Query(ctx,
		"SELECT "+credentialColumns+" FROM credentials c ORDER BY created_at, name, id",
	)
	if err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	defer rows.Close()

	var result []Credential
	for rows.Next() {
		var c Credential
		if err := scanCredential(rows, &c); err != nil {
			return nil, fmt.Errorf("scan credential: %w", err)
		}
		result = append(result, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate credentials: %w", err)
	}
	return result, nil
}

const credentialColumns = `c.id::text, c.name, c.token_prefix, c.status, c.rate_per_minute, c.created_at, c.updated_at, c.revoked_at,
 (SELECT array_agg(a.slug ORDER BY a.slug)
  FROM credential_accounts ca JOIN accounts a ON a.id = ca.account_id
  WHERE ca.credential_id = c.id),
 (SELECT jsonb_agg(jsonb_build_object(
   'AccountSlug', COALESCE(a.slug, ''), 'OperationID', op.operation_id,
   'Method', op.method, 'FixedFilters', NULLIF(op.fixed_filters, '{}'::jsonb)
  ) ORDER BY a.slug, op.operation_id)
  FROM credential_operations op LEFT JOIN accounts a ON a.id = op.account_id
  WHERE op.credential_id = c.id)`

func scanCredential(row pgx.Row, credential *Credential, extra ...any) error {
	columns := []any{
		&credential.ID, &credential.Name, &credential.TokenPrefix, &credential.Status,
		&credential.RatePerMinute, &credential.CreatedAt, &credential.UpdatedAt, &credential.RevokedAt,
		&credential.Accounts, &credential.Operations,
	}
	return row.Scan(append(columns, extra...)...)
}

// RevokeCredential marks a credential as revoked.
func (s *Store) RevokeCredential(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE credentials
		 SET status = 'revoked', revoked_at = COALESCE(revoked_at, now()), updated_at = now()
		 WHERE id = $1`,
		id,
	)
	if isInvalidUUID(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("revoke credential: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetCredentialPermissions replaces the granted accounts and operations of a
// credential inside one transaction.
func (s *Store) SetCredentialPermissions(ctx context.Context, id string, accountSlugs []string, operations []OperationGrant) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin credential permissions transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	var exists bool
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM credentials WHERE id = $1 FOR UPDATE)", id).Scan(&exists)
	if isInvalidUUID(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lock credential: %w", err)
	}
	if !exists {
		return ErrNotFound
	}

	accountIDs := make(map[string]string, len(accountSlugs))
	for _, slug := range accountSlugs {
		var accountID string
		err := tx.QueryRow(ctx, "SELECT id::text FROM accounts WHERE slug = $1", slug).Scan(&accountID)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("account %q: %w", slug, ErrNotFound)
		}
		if err != nil {
			return fmt.Errorf("resolve account %q: %w", slug, err)
		}
		accountIDs[slug] = accountID
	}

	if _, err := tx.Exec(ctx, "DELETE FROM credential_operations WHERE credential_id = $1", id); err != nil {
		return fmt.Errorf("clear credential operations: %w", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM credential_accounts WHERE credential_id = $1", id); err != nil {
		return fmt.Errorf("clear credential accounts: %w", err)
	}
	for _, accountID := range accountIDs {
		if _, err := tx.Exec(ctx, "INSERT INTO credential_accounts (credential_id, account_id) VALUES ($1, $2)", id, accountID); err != nil {
			return fmt.Errorf("insert credential account: %w", err)
		}
	}

	for _, op := range operations {
		var accountID *string
		if op.AccountSlug != "" || len(accountIDs) > 0 {
			value, ok := accountIDs[op.AccountSlug]
			if !ok {
				return fmt.Errorf("operation grant account %q: %w", op.AccountSlug, ErrNotFound)
			}
			accountID = &value
		}
		rawFilters, err := marshalFilters(op.FixedFilters)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			"INSERT INTO credential_operations (credential_id, account_id, operation_id, method, fixed_filters) VALUES ($1, $2, $3, $4, $5)",
			id, accountID, op.OperationID, op.Method, rawFilters,
		); err != nil {
			return fmt.Errorf("insert credential operation: %w", err)
		}
	}

	if _, err := tx.Exec(ctx, "UPDATE credentials SET updated_at = now() WHERE id = $1", id); err != nil {
		return fmt.Errorf("update credential timestamp: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit credential permissions: %w", err)
	}
	return nil
}

// SetCredentialRate updates the optional per-credential request rate per
// account. Pass nil to clear the limit.
func (s *Store) SetCredentialRate(ctx context.Context, id string, ratePerMinute *int) error {
	if ratePerMinute != nil && *ratePerMinute < 1 {
		return errors.New("storage: rate per minute must be at least 1")
	}
	tag, err := s.pool.Exec(ctx,
		"UPDATE credentials SET rate_per_minute = $2, updated_at = now() WHERE id = $1",
		id, ratePerMinute,
	)
	if isInvalidUUID(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("set credential rate: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func marshalFilters(filters map[string][]string) ([]byte, error) {
	if len(filters) == 0 {
		return []byte("{}"), nil
	}
	raw, err := json.Marshal(filters)
	if err != nil {
		return nil, fmt.Errorf("marshal fixed filters: %w", err)
	}
	return raw, nil
}

func unmarshalFilters(raw []byte, dst *map[string][]string) error {
	if len(raw) == 0 || string(raw) == "{}" {
		*dst = nil
		return nil
	}
	var parsed map[string][]string
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("unmarshal fixed filters: %w", err)
	}
	if len(parsed) == 0 {
		*dst = nil
		return nil
	}
	*dst = parsed
	return nil
}

func isInvalidUUID(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "22P02"
}
