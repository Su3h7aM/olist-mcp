// Package storage persists gateway accounts and credentials.
package storage

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/advisory"
	"github.com/Su3h7aM/olist-mcp/internal/keyring"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Field identifies a sealed value for associated data.
type Field string

const (
	// FieldClientSecret identifies the OAuth client secret.
	FieldClientSecret Field = "client_secret"
	// FieldAccessToken identifies an access token.
	FieldAccessToken Field = "access_token"
	// FieldRefreshToken identifies a refresh token.
	FieldRefreshToken Field = "refresh_token"
	// FieldIdentity identifies an Olist company identity.
	FieldIdentity Field = "identity"
	// FieldPKCEVerifier identifies a PKCE verifier.
	FieldPKCEVerifier Field = "pkce_verifier"
)

// Store persists accounts. Keys may be nil for operations that do not use secrets.
type Store struct {
	pool *pgxpool.Pool
	keys *keyring.Keyring
}

// New creates a store using the supplied pool and optional keyring.
func New(pool *pgxpool.Pool, keys *keyring.Keyring) *Store {
	return &Store{
		pool: pool,
		keys: keys,
	}
}

// SealedColumns holds the three database columns for a sealed value.
type SealedColumns struct {
	// KeyID identifies the encryption key.
	KeyID string
	// Nonce is the encryption nonce.
	Nonce []byte
	// Ciphertext is the encrypted value.
	Ciphertext []byte
}

// Values returns the columns in database order.
func (c *SealedColumns) Values() []any {
	return []any{c.KeyID, c.Nonce, c.Ciphertext}
}

// Destinations returns scan destinations in database order.
func (c *SealedColumns) Destinations() []any {
	return []any{&c.KeyID, &c.Nonce, &c.Ciphertext}
}

// Seal encrypts a value and returns its database columns.
func (s *Store) Seal(accountID string, field Field, value []byte) (SealedColumns, error) {
	if s.keys == nil {
		return SealedColumns{}, errors.New("keyring is required")
	}
	sealed, err := s.keys.Seal(accountID, string(field), value)
	if err != nil {
		return SealedColumns{}, err
	}
	return SealedColumns{
		KeyID:      sealed.KeyID,
		Nonce:      sealed.Nonce,
		Ciphertext: sealed.Ciphertext,
	}, nil
}

// Open decrypts a value from its database columns.
func (s *Store) Open(accountID string, field Field, columns SealedColumns) ([]byte, error) {
	if s.keys == nil {
		return nil, errors.New("keyring is required")
	}
	return s.keys.Open(accountID, string(field), keyring.Sealed{
		KeyID:      columns.KeyID,
		Nonce:      columns.Nonce,
		Ciphertext: columns.Ciphertext,
	})
}

const (
	// initialMigration holds the whole schema of the first release.
	initialMigration = "001_initial_schema.sql"
	// pilotMigration is the last migration of the pilot database before the
	// squash. The pilot already has the schema that initialMigration describes.
	pilotMigration = "085_clean_code_lookup_placeholders.sql"
)

// ErrUnsupportedSchema reports a database that the squashed migrations cannot upgrade.
var ErrUnsupportedSchema = errors.New("storage: the database is older than migration " + pilotMigration + " and cannot be upgraded; restore it from a backup of the pilot at or after that migration")

// Migrate applies embedded migrations under a database lock.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", advisory.Migration); err != nil {
		return fmt.Errorf("lock migrations: %w", err)
	}
	// Closing the connection also releases the lock if the context is cancelled.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(cleanup, "SELECT pg_advisory_unlock($1)", advisory.Migration); err != nil {
			_ = conn.Hijack().Close(cleanup)
		}
	}()
	if _, err = conn.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
		return fmt.Errorf("create migration table: %w", err)
	}
	if err = adoptPilotSchema(ctx, conn); err != nil {
		return err
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		name := entry.Name()
		var exists bool
		if err = conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name=$1)", name).Scan(&exists); err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if exists {
			continue
		}
		sql, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", name, err)
		}
		if _, err = tx.Exec(ctx, string(sql)); err == nil {
			_, err = tx.Exec(ctx, "INSERT INTO schema_migrations(name) VALUES($1)", name)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if err = tx.Commit(ctx); err != nil {
			return fmt.Errorf("migration %s: %w", name, err)
		}
	}
	return nil
}

// adoptPilotSchema marks the initial migration as applied on the pilot
// database, which has its schema from the 85 migrations that the initial one
// replaced. A fresh database is left alone, and any other database is refused.
func adoptPilotSchema(ctx context.Context, conn *pgxpool.Conn) error {
	var total int
	var initial, pilot bool
	err := conn.QueryRow(ctx, `SELECT count(*), COALESCE(bool_or(name = $1), false), COALESCE(bool_or(name = $2), false)
		FROM schema_migrations`, initialMigration, pilotMigration).Scan(&total, &initial, &pilot)
	if err != nil {
		return fmt.Errorf("read migration history: %w", err)
	}
	switch {
	case total == 0 || initial:
		return nil
	case !pilot:
		return ErrUnsupportedSchema
	}
	if _, err = conn.Exec(ctx, "INSERT INTO schema_migrations(name) VALUES($1)", initialMigration); err != nil {
		return fmt.Errorf("adopt pilot schema: %w", err)
	}
	return nil
}

// Add registers an account and seals its client secret.
func (s *Store) Add(ctx context.Context, slug, name, clientID string, secret []byte) (accounts.Account, error) {
	return s.addAccount(ctx, slug, name, clientID, secret, nil)
}

func (s *Store) AddAccount(ctx context.Context, slug, name, clientID string, secret []byte, audit AuditEvent) (accounts.Account, error) {
	return s.addAccount(ctx, slug, name, clientID, secret, &audit)
}

func (s *Store) addAccount(ctx context.Context, slug, name, clientID string, secret []byte, audit *AuditEvent) (accounts.Account, error) {
	if err := accounts.ValidateSlug(slug); err != nil {
		return accounts.Account{}, err
	}
	if s.keys == nil {
		return accounts.Account{}, errors.New("keyring is required")
	}
	if name == "" || clientID == "" || len(secret) == 0 {
		return accounts.Account{}, errors.New("name, client ID and secret are required")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return accounts.Account{}, fmt.Errorf("begin account transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	var a accounts.Account
	err = tx.QueryRow(ctx, "INSERT INTO accounts(slug,name) VALUES($1,$2) RETURNING id::text,slug,name,status", slug, name).Scan(&a.ID, &a.Slug, &a.Name, &a.Status)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "accounts_slug_key" {
			return a, ErrSlugExists
		}
		return a, fmt.Errorf("insert account: %w", err)
	}
	sealed, err := s.Seal(a.ID, FieldClientSecret, secret)
	if err != nil {
		return a, err
	}
	_, err = tx.Exec(ctx, "INSERT INTO client_credentials(account_id,client_id,secret_key_id,secret_nonce,secret_ciphertext) VALUES($1,$2,$3,$4,$5)", append([]any{a.ID, clientID}, sealed.Values()...)...)
	if err != nil {
		return a, fmt.Errorf("insert client credentials: %w", err)
	}
	if audit != nil {
		audit.Target = a.ID
		if err = writeAudit(ctx, tx, *audit); err != nil {
			return accounts.Account{}, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return accounts.Account{}, fmt.Errorf("commit account: %w", err)
	}
	return a, nil
}

// List returns accounts without opening secrets.
func (s *Store) List(ctx context.Context) ([]accounts.Account, error) {
	rows, err := s.pool.Query(ctx, "SELECT id::text,slug,name,status FROM accounts ORDER BY slug")
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	defer rows.Close()
	var result []accounts.Account
	for rows.Next() {
		var a accounts.Account
		if err := rows.Scan(&a.ID, &a.Slug, &a.Name, &a.Status); err != nil {
			return nil, fmt.Errorf("scan account: %w", err)
		}
		result = append(result, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate accounts: %w", err)
	}
	return result, nil
}

// Disable disables an account without opening secrets.
func (s *Store) Disable(ctx context.Context, slug string) error {
	if err := accounts.ValidateSlug(slug); err != nil {
		return err
	}
	var id string
	return noRows(s.pool.QueryRow(ctx, disableAccount, slug).Scan(&id))
}
