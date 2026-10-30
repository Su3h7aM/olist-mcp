// Package refreshtokens persists rotating OAuth refresh tokens for MCP clients.
// It stores only SHA-256 hashes. A token is single use: every successful
// rotation consumes the presented token and returns a new one. Presenting an
// already-rotated token revokes the entire token family, as required for public
// clients by the MCP authorization spec.
package refreshtokens

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

const (
	secretBytes = 32
	// tokenLength is base64url (unpadded) of 32 random bytes.
	tokenLength = 43
	maxAccounts = 50
	maxScopes   = 10
	// maxTTL bounds a refresh token lifetime at 400 days.
	maxTTL = 400 * 24 * time.Hour
)

var (
	// ErrInvalid reports an unknown, expired or revoked token.
	ErrInvalid = errors.New("invalid refresh token")
	// ErrReuse reports a replayed token; the family has been revoked.
	ErrReuse = errors.New("refresh token reuse detected")
)

// Session is the grant a refresh token belongs to. It is returned on rotation
// so the caller can mint a new access token without a second lookup.
type Session struct {
	ClientID string
	Owner    string
	Accounts []string
	Scopes   []string
	Audience string
	Expires  time.Time
}

// Store persists refresh tokens. It is safe for concurrent use when the
// database pool is limited to one connection, which Open enforces.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS oauth_refresh_family (
	family_hash BLOB PRIMARY KEY,
	client_id TEXT NOT NULL,
	owner TEXT NOT NULL,
	accounts TEXT NOT NULL,
	scopes TEXT NOT NULL,
	audience TEXT NOT NULL,
	created_at TEXT NOT NULL,
	revoked_at TEXT,
	ttl_seconds INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS oauth_refresh_token (
	token_hash BLOB PRIMARY KEY,
	family_hash BLOB NOT NULL REFERENCES oauth_refresh_family(family_hash) ON DELETE CASCADE,
	expires_at TEXT NOT NULL,
	rotated_at TEXT,
	replaced_by BLOB
);`

// Open creates the tables in db and returns a Store. db must be non-nil. It
// limits db to one connection, so each transaction is serialized, and enforces
// foreign keys on that connection. The caller owns db and must not raise its
// pool limit while the store is in use.
func Open(ctx context.Context, db *sql.DB) (*Store, error) {
	return newStore(ctx, db, time.Now)
}

func newStore(ctx context.Context, db *sql.DB, now func() time.Time) (*Store, error) {
	if db == nil || now == nil {
		return nil, errors.New("database required")
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return nil, fail(err)
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, fail(err)
	}
	return &Store{db: db, now: now}, nil
}

// Issue stores a new token family and returns the raw token, shown once, and
// its family ID. The TTL is rounded up to whole seconds and applies to this
// token and to every token rotated from it, so a family keeps one lifetime.
// Session.Expires is ignored: the expiry is decided here and reported by Rotate.
// A rejected session returns ErrInvalid.
func (s *Store) Issue(ctx context.Context, session Session, ttl time.Duration) (token, family string, err error) {
	if err := validateSession(session); err != nil {
		return "", "", err
	}
	if ttl <= 0 || ttl > maxTTL {
		return "", "", ErrInvalid
	}
	accountsJSON, err := json.Marshal(session.Accounts)
	if err != nil {
		return "", "", ErrInvalid
	}
	scopesJSON, err := json.Marshal(session.Scopes)
	if err != nil {
		return "", "", ErrInvalid
	}
	token, err = randomSecret()
	if err != nil {
		return "", "", err
	}
	family, err = randomSecret()
	if err != nil {
		return "", "", err
	}
	ttlSeconds := int64((ttl + time.Second - 1) / time.Second)
	now := s.now().UTC()
	stamp := timestamp.Format(now)
	expires := timestamp.Format(now.Add(time.Duration(ttlSeconds) * time.Second))

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", fail(err)
	}
	defer tx.Rollback()

	_, err = tx.ExecContext(ctx, `INSERT INTO oauth_refresh_family
		(family_hash, client_id, owner, accounts, scopes, audience, created_at, ttl_seconds)
		VALUES (?,?,?,?,?,?,?,?)`,
		hash(family), session.ClientID, session.Owner, string(accountsJSON), string(scopesJSON),
		session.Audience, stamp, ttlSeconds)
	if err != nil {
		return "", "", fail(err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO oauth_refresh_token (token_hash, family_hash, expires_at) VALUES (?,?,?)`,
		hash(token), hash(family), expires)
	if err != nil {
		return "", "", fail(err)
	}
	if err := tx.Commit(); err != nil {
		return "", "", fail(err)
	}
	return token, family, nil
}

// Rotate consumes token and returns its session with a fresh token in the same
// family. Rotating an unknown, expired or revoked token returns ErrInvalid.
// Rotating a token that was already rotated revokes the whole family and
// returns ErrReuse. The returned Session.Expires is the new token's expiry.
func (s *Store) Rotate(ctx context.Context, token string) (Session, string, error) {
	if !validToken(token) {
		return Session{}, "", ErrInvalid
	}
	now := s.now().UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, "", fail(err)
	}
	defer tx.Rollback()

	var (
		familyHash   []byte
		expiresAt    string
		rotatedAt    sql.NullString
		revokedAt    sql.NullString
		clientID     string
		owner        string
		accountsJSON string
		scopesJSON   string
		audience     string
		ttlSeconds   int64
	)
	err = tx.QueryRowContext(ctx, `SELECT t.family_hash, t.expires_at, t.rotated_at,
			f.revoked_at, f.client_id, f.owner, f.accounts, f.scopes, f.audience, f.ttl_seconds
		FROM oauth_refresh_token t
		JOIN oauth_refresh_family f ON f.family_hash = t.family_hash
		WHERE t.token_hash = ?`, hash(token)).
		Scan(&familyHash, &expiresAt, &rotatedAt, &revokedAt,
			&clientID, &owner, &accountsJSON, &scopesJSON, &audience, &ttlSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, "", ErrInvalid
	}
	if err != nil {
		return Session{}, "", fail(err)
	}
	if revokedAt.Valid {
		return Session{}, "", ErrInvalid
	}
	// A token that was already rotated is a replay: the whole family dies.
	if rotatedAt.Valid {
		return Session{}, "", revokeFamilyTx(ctx, tx, familyHash, now)
	}
	if !now.Before(mustTime(expiresAt)) || ttlSeconds <= 0 {
		return Session{}, "", ErrInvalid
	}

	fresh, err := randomSecret()
	if err != nil {
		return Session{}, "", err
	}
	// The conditional update makes concurrent rotation safe: exactly one caller
	// can consume the row.
	res, err := tx.ExecContext(ctx, `UPDATE oauth_refresh_token SET rotated_at=?, replaced_by=?
		WHERE token_hash=? AND rotated_at IS NULL`,
		timestamp.Format(now), hash(fresh), hash(token))
	if err != nil {
		return Session{}, "", fail(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Session{}, "", fail(err)
	}
	if n != 1 {
		return Session{}, "", revokeFamilyTx(ctx, tx, familyHash, now)
	}
	expires := now.Add(time.Duration(ttlSeconds) * time.Second)
	_, err = tx.ExecContext(ctx, `INSERT INTO oauth_refresh_token (token_hash, family_hash, expires_at) VALUES (?,?,?)`,
		hash(fresh), familyHash, timestamp.Format(expires))
	if err != nil {
		return Session{}, "", fail(err)
	}
	var accounts, scopes []string
	if err := json.Unmarshal([]byte(accountsJSON), &accounts); err != nil {
		return Session{}, "", fmt.Errorf("stored accounts are invalid: %w", err)
	}
	if err := json.Unmarshal([]byte(scopesJSON), &scopes); err != nil {
		return Session{}, "", fmt.Errorf("stored scopes are invalid: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Session{}, "", fail(err)
	}
	return Session{
		ClientID: clientID,
		Owner:    owner,
		Accounts: accounts,
		Scopes:   scopes,
		Audience: audience,
		Expires:  expires,
	}, fresh, nil
}

// Revoke revokes the family that token belongs to. An unknown or malformed
// token is not an error, so revocation cannot be used to probe tokens.
func (s *Store) Revoke(ctx context.Context, token string) error {
	if !validToken(token) {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE oauth_refresh_family SET revoked_at=?
		WHERE revoked_at IS NULL
		AND family_hash IN (SELECT family_hash FROM oauth_refresh_token WHERE token_hash = ?)`,
		timestamp.Format(s.now()), hash(token))
	if err != nil {
		return fail(err)
	}
	return nil
}

// revokeFamilyTx revokes the family inside tx, commits, and reports ErrReuse,
// so a replayed token cannot be retried and no sibling token survives.
func revokeFamilyTx(ctx context.Context, tx *sql.Tx, familyHash []byte, now time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE oauth_refresh_family SET revoked_at=?
		WHERE family_hash=? AND revoked_at IS NULL`, timestamp.Format(now), familyHash)
	if err != nil {
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}
	return ErrReuse
}

func validateSession(session Session) error {
	if strings.TrimSpace(session.ClientID) == "" ||
		strings.TrimSpace(session.Owner) == "" ||
		strings.TrimSpace(session.Audience) == "" {
		return ErrInvalid
	}
	if err := validateUnique(session.Accounts, maxAccounts); err != nil {
		return err
	}
	return validateUnique(session.Scopes, maxScopes)
}

func validateUnique(values []string, limit int) error {
	if len(values) == 0 || len(values) > limit {
		return ErrInvalid
	}
	seen := make(map[string]bool, len(values))
	for _, v := range values {
		if v == "" || seen[v] {
			return ErrInvalid
		}
		seen[v] = true
	}
	return nil
}

// validToken rejects anything this package could not have issued, before the
// database is touched.
func validToken(token string) bool {
	if len(token) != tokenLength {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	return err == nil && len(raw) == secretBytes
}

func hash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

func randomSecret() (string, error) {
	buf := make([]byte, secretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		// Stored values are written by this package, so a parse failure is
		// corruption. Treat it as expired so the token fails closed.
		return time.Time{}
	}
	return t
}

// fail wraps a database error with a fixed prefix. Callers never see the
// statement, and no token value is ever part of an error.
func fail(err error) error {
	return fmt.Errorf("refresh token store: %w", err)
}
