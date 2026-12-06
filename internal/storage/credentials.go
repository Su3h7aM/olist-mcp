package storage

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Credential status values stored in the credentials table.
const (
	CredentialStatusActive  = "active"
	CredentialStatusRevoked = "revoked"
)

// ModuleGrant gives one account one level of a module. The level includes the
// lower ones. Fixed filters are indexed by operation ID because routes can
// have different parameters.
type ModuleGrant struct {
	AccountSlug  string
	Module       string
	Level        catalog.Capability
	FixedFilters map[string]map[string][]string
}

// Scope is the module with the highest capability that the grant gives.
func (g ModuleGrant) Scope() catalog.Scope {
	return catalog.Scope{Module: g.Module, Capability: g.Level}
}

// Credential is a caller credential with its granted accounts and modules.
// It never holds a plaintext token.
type Credential struct {
	ID            string        `db:"id"`
	Name          string        `db:"name"`
	TokenPrefix   string        `db:"token_prefix"`
	Status        string        `db:"status"`
	RatePerMinute *int          `db:"rate_per_minute"`
	Accounts      []string      `db:"accounts"`
	Grants        []ModuleGrant `db:"grants"`
	CreatedAt     time.Time     `db:"created_at"`
	UpdatedAt     time.Time     `db:"updated_at"`
	RevokedAt     *time.Time    `db:"revoked_at"`
}

// AuthenticatedCredential holds a credential and its stored SHA-256 digest for
// constant-time verification during authentication.
type AuthenticatedCredential struct {
	Credential
	TokenHash [sha256.Size]byte
}

func (s *Store) Authenticate(ctx context.Context, tokenHash [sha256.Size]byte) (*policy.Credential, error) {
	stored, err := s.CredentialByTokenHash(ctx, tokenHash)
	if errors.Is(err, ErrNotFound) {
		return nil, policy.ErrCredentialNotFound
	}
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(stored.TokenHash[:], tokenHash[:]) != 1 || stored.Status != CredentialStatusActive {
		return nil, policy.ErrCredentialNotFound
	}
	accs := make(map[string]map[string]policy.ModuleGrant, len(stored.Accounts))
	for _, slug := range stored.Accounts {
		accs[slug] = make(map[string]policy.ModuleGrant)
	}
	for _, grant := range stored.Grants {
		if grants := accs[grant.AccountSlug]; grants != nil {
			grants[grant.Module] = policy.ModuleGrant{Level: grant.Level, Filters: grant.FixedFilters}
		}
	}
	var ratePerMinute int
	if stored.RatePerMinute != nil {
		ratePerMinute = *stored.RatePerMinute
	}
	return &policy.Credential{
		ID: stored.ID, Name: stored.Name, TokenPrefix: stored.TokenPrefix,
		RatePerMinute: ratePerMinute, Accounts: accs,
	}, nil
}

// ErrCredentialRevoked refuses a change of a revoked credential.
var ErrCredentialRevoked = errors.New("credential is revoked")

// CreateCredential inserts an active credential with its token prefix and
// SHA-256 token hash.
func (s *Store) CreateCredential(ctx context.Context, name, tokenPrefix string, tokenHash [sha256.Size]byte, event AuditEvent) (Credential, error) {
	if name == "" || tokenPrefix == "" {
		return Credential{}, errors.New("storage: credential name and token prefix are required")
	}
	var c Credential
	err := s.audited(ctx, event, func(tx pgx.Tx, audit *AuditEvent) error {
		err := tx.QueryRow(ctx,
			`INSERT INTO credentials (name, token_prefix, token_hash)
			 VALUES ($1, $2, $3)
			 RETURNING id::text, name, token_prefix, status, rate_per_minute, created_at, updated_at, revoked_at`,
			name, tokenPrefix, tokenHash[:],
		).Scan(&c.ID, &c.Name, &c.TokenPrefix, &c.Status, &c.RatePerMinute, &c.CreatedAt, &c.UpdatedAt, &c.RevokedAt)
		audit.Target = c.ID
		return err
	})
	if err != nil {
		return Credential{}, fmt.Errorf("insert credential: %w", err)
	}
	return c, nil
}

// CredentialByTokenHash returns the credential that matches tokenHash, along
// with its granted accounts, module grants, and stored hash digest. The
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
// with their granted accounts and module grants.
func (s *Store) ListCredentials(ctx context.Context) ([]Credential, error) {
	rows, err := s.pool.Query(ctx,
		"SELECT "+credentialColumns+" FROM credentials c ORDER BY created_at, name, id",
	)
	if err != nil {
		return nil, fmt.Errorf("list credentials: %w", err)
	}
	scanFailed := false
	result, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Credential, error) {
		credential, err := pgx.RowToStructByName[Credential](row)
		if err != nil {
			scanFailed = true
			return Credential{}, fmt.Errorf("scan credential: %w", err)
		}
		return credential, nil
	})
	if err != nil && scanFailed {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("iterate credentials: %w", err)
	}
	return result, nil
}

const credentialColumns = `c.id::text, c.name, c.token_prefix, c.status, c.rate_per_minute, c.created_at, c.updated_at, c.revoked_at,
 (SELECT array_agg(a.slug ORDER BY a.slug)
  FROM credential_accounts ca JOIN accounts a ON a.id = ca.account_id
  WHERE ca.credential_id = c.id) AS accounts,
 (SELECT jsonb_agg(jsonb_build_object(
   'AccountSlug', a.slug, 'Module', g.module, 'Level', g.level,
   'FixedFilters', NULLIF(g.fixed_filters, '{}'::jsonb)
  ) ORDER BY a.slug, g.module)
  FROM credential_module_grants g JOIN accounts a ON a.id = g.account_id
  WHERE g.credential_id = c.id) AS grants`

func scanCredential(row pgx.Row, credential *Credential, extra ...any) error {
	columns := []any{
		&credential.ID, &credential.Name, &credential.TokenPrefix, &credential.Status,
		&credential.RatePerMinute, &credential.CreatedAt, &credential.UpdatedAt, &credential.RevokedAt,
		&credential.Accounts, &credential.Grants,
	}
	return row.Scan(append(columns, extra...)...)
}

// RevokeCredential marks a credential as revoked. Revoking a revoked
// credential keeps its first revocation time.
func (s *Store) RevokeCredential(ctx context.Context, id string, event AuditEvent) error {
	err := s.audited(ctx, event, func(tx pgx.Tx, audit *AuditEvent) error {
		return noRows(tx.QueryRow(ctx,
			`UPDATE credentials
			 SET status = 'revoked', revoked_at = COALESCE(revoked_at, now()), updated_at = now()
			 WHERE id = $1 RETURNING id::text`,
			id,
		).Scan(&audit.Target))
	})
	if errors.Is(err, ErrNotFound) || isInvalidUUID(err) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("revoke credential: %w", err)
	}
	return nil
}

// SetCredentialPermissions replaces all granted accounts and module grants of an
// active credential.
func (s *Store) SetCredentialPermissions(ctx context.Context, id string, accountSlugs []string, grants []ModuleGrant, event AuditEvent) error {
	return s.changeCredential(ctx, id, event, func(tx pgx.Tx, audit *AuditEvent) error {
		if err := checkFixedFilterChanges(ctx, tx, id, func(string) bool { return true }, grants, nil, audit); err != nil {
			return err
		}
		accountIDs, err := accountIDsBySlug(ctx, tx, accountSlugs)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM credential_accounts WHERE credential_id = $1", id); err != nil {
			return fmt.Errorf("clear credential accounts: %w", err)
		}
		for _, accountID := range accountIDs {
			if _, err := tx.Exec(ctx, "INSERT INTO credential_accounts (credential_id, account_id) VALUES ($1, $2)", id, accountID); err != nil {
				return fmt.Errorf("insert credential account: %w", err)
			}
		}
		return insertGrants(ctx, tx, id, accountIDs, grants)
	})
}

// SetCredentialAccountPermissions grants the listed accounts to an active
// credential and replaces the grants of those accounts only. The other
// accounts keep their grants. The levels of an account and an existing filter
// can change only if reviewed contains the revision that the editor showed.
func (s *Store) SetCredentialAccountPermissions(ctx context.Context, id string, accountSlugs []string, grants []ModuleGrant, reviewed []string, event AuditEvent) error {
	return s.changeCredential(ctx, id, event, func(tx pgx.Tx, audit *AuditEvent) error {
		if err := checkLevelChanges(ctx, tx, id, accountSlugs, grants, reviewed); err != nil {
			return err
		}
		check := func(filter FixedFilterChange, values []string) bool {
			return slices.Contains(reviewed, FixedFilterRevision(id, filter.Account, filter.Operation, filter.Parameter, values))
		}
		if err := checkFixedFilterChanges(ctx, tx, id, func(slug string) bool { return slices.Contains(accountSlugs, slug) }, grants, check, audit); err != nil {
			return err
		}
		accountIDs, err := accountIDsBySlug(ctx, tx, accountSlugs)
		if err != nil {
			return err
		}
		for _, accountID := range accountIDs {
			if _, err := tx.Exec(ctx, "INSERT INTO credential_accounts (credential_id, account_id) VALUES ($1, $2) ON CONFLICT DO NOTHING", id, accountID); err != nil {
				return fmt.Errorf("insert credential account: %w", err)
			}
			if _, err := tx.Exec(ctx, "DELETE FROM credential_module_grants WHERE credential_id = $1 AND account_id = $2", id, accountID); err != nil {
				return fmt.Errorf("clear account grants: %w", err)
			}
		}
		return insertGrants(ctx, tx, id, accountIDs, grants)
	})
}

// RemoveCredentialAccount takes one account and its grants away from an
// active credential. The error is ErrNotFound when the account is not granted.
func (s *Store) RemoveCredentialAccount(ctx context.Context, id, accountSlug string, event AuditEvent) error {
	return s.changeCredential(ctx, id, event, func(tx pgx.Tx, audit *AuditEvent) error {
		if err := checkFixedFilterChanges(ctx, tx, id, func(slug string) bool { return slug == accountSlug }, nil, nil, audit); err != nil {
			return err
		}
		// The foreign key removes the grants of the account.
		tag, err := tx.Exec(ctx, `DELETE FROM credential_accounts ca USING accounts a
			WHERE ca.credential_id = $1 AND a.id = ca.account_id AND a.slug = $2`, id, accountSlug)
		if err != nil {
			return fmt.Errorf("remove credential account: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// SetCredentialRate updates the optional per-credential request rate per
// account of an active credential. Pass nil to clear the limit.
func (s *Store) SetCredentialRate(ctx context.Context, id string, ratePerMinute *int, event AuditEvent) error {
	if ratePerMinute != nil && *ratePerMinute < 1 {
		return errors.New("storage: rate per minute must be at least 1")
	}
	return s.changeCredential(ctx, id, event, func(tx pgx.Tx, _ *AuditEvent) error {
		if _, err := tx.Exec(ctx, "UPDATE credentials SET rate_per_minute = $2 WHERE id = $1", id, ratePerMinute); err != nil {
			return fmt.Errorf("set credential rate: %w", err)
		}
		return nil
	})
}

// changeCredential locks an active credential, applies change and writes the
// audit event in one transaction. The error is ErrNotFound for an unknown
// credential and ErrCredentialRevoked for a revoked one.
func (s *Store) changeCredential(ctx context.Context, id string, event AuditEvent, change func(pgx.Tx, *AuditEvent) error) error {
	return s.audited(ctx, event, func(tx pgx.Tx, audit *AuditEvent) error {
		var status string
		err := noRows(tx.QueryRow(ctx, "SELECT id::text, status FROM credentials WHERE id = $1 FOR UPDATE", id).Scan(&audit.Target, &status))
		switch {
		case errors.Is(err, ErrNotFound) || isInvalidUUID(err):
			return ErrNotFound
		case err != nil:
			return fmt.Errorf("lock credential: %w", err)
		case status != CredentialStatusActive:
			return ErrCredentialRevoked
		}
		if err := change(tx, audit); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE credentials SET updated_at = now() WHERE id = $1", id); err != nil {
			return fmt.Errorf("update credential timestamp: %w", err)
		}
		return nil
	})
}

func accountIDsBySlug(ctx context.Context, tx pgx.Tx, slugs []string) (map[string]string, error) {
	ids := make(map[string]string, len(slugs))
	for _, slug := range slugs {
		var accountID string
		err := noRows(tx.QueryRow(ctx, "SELECT id::text FROM accounts WHERE slug = $1", slug).Scan(&accountID))
		if err != nil {
			return nil, fmt.Errorf("resolve account %q: %w", slug, err)
		}
		ids[slug] = accountID
	}
	return ids, nil
}

func insertGrants(ctx context.Context, tx pgx.Tx, credentialID string, accountIDs map[string]string, grants []ModuleGrant) error {
	for _, grant := range grants {
		accountID, ok := accountIDs[grant.AccountSlug]
		if !ok {
			return fmt.Errorf("module grant account %q: %w", grant.AccountSlug, ErrNotFound)
		}
		filters := grant.FixedFilters
		if filters == nil {
			filters = map[string]map[string][]string{}
		}
		if _, err := tx.Exec(ctx,
			"INSERT INTO credential_module_grants (credential_id, account_id, module, level, fixed_filters) VALUES ($1, $2, $3, $4, $5)",
			credentialID, accountID, grant.Module, grant.Level, filters,
		); err != nil {
			return fmt.Errorf("insert credential module grant: %w", err)
		}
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
