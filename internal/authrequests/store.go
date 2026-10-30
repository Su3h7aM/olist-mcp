// Package authrequests stores OAuth authorization requests, explicit owner
// approvals and single-use authorization codes in the control database. It
// opens no listener and implements no protocol endpoint, and it issues no
// tokens. Only SHA-256 hashes of request IDs and codes are stored.
package authrequests

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

const (
	requestTTL      = 10 * time.Minute
	codeTTL         = 60 * time.Second
	maxAccounts     = 50
	maxScopeBytes   = 512
	maxURILength    = 2048
	maxStateBytes   = 512
	secretBytes     = 32
	maxVerifierLen  = 128
	minVerifierLen  = 43
	challengeLength = 43 // base64url of a SHA-256 digest, unpadded
)

var (
	// ErrInvalidInput reports a malformed request, approval or verifier.
	ErrInvalidInput = errors.New("invalid authorization request")
	// ErrNotFound reports a request ID that does not exist or was denied.
	ErrNotFound = errors.New("authorization request not found")
	// ErrExpired reports an expired request or code.
	ErrExpired = errors.New("authorization expired")
	// ErrAlreadyApproved reports a second approval of the same request.
	ErrAlreadyApproved = errors.New("authorization request already approved")
	// ErrInvalidCode reports a code that was never issued.
	ErrInvalidCode = errors.New("invalid authorization code")
	// ErrCodeUsed reports a replayed code.
	ErrCodeUsed = errors.New("authorization code already used")
	// ErrMismatch reports a client, redirect or PKCE mismatch. The message is
	// generic, so the reason cannot be probed.
	ErrMismatch = errors.New("authorization code does not match this request")

	clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	accountPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]+$`)
)

// Request is what a client asks for. Its redirect URI and challenge are bound
// to the request and checked again at consumption.
type Request struct {
	ClientID      string
	RedirectURI   string
	CodeChallenge string // S256 only: base64url(SHA-256(verifier)), unpadded
	Scope         string
	Resource      string // canonical https URL of the protected resource
	State         string // opaque client value, echoed back on the redirect
}

// Grant is what a consumed code yields: the owner and the accounts they chose.
type Grant struct {
	ClientID    string
	RedirectURI string
	Owner       string
	Accounts    []string
	Scope       string
	Resource    string
}

// Store persists requests, approvals and codes. It is safe for concurrent use
// when the database connection pool is limited to one connection, which Open
// enforces.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

const schema = `
CREATE TABLE IF NOT EXISTS oauth_auth_requests (
	request_hash BLOB PRIMARY KEY,
	client_id TEXT NOT NULL,
	redirect_uri TEXT NOT NULL,
	code_challenge TEXT NOT NULL,
	scope TEXT NOT NULL,
	resource TEXT NOT NULL,
	state TEXT NOT NULL DEFAULT '',
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS oauth_auth_approvals (
	request_hash BLOB PRIMARY KEY REFERENCES oauth_auth_requests(request_hash) ON DELETE CASCADE,
	owner TEXT NOT NULL,
	accounts TEXT NOT NULL,
	approved_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS oauth_auth_codes (
	code_hash BLOB PRIMARY KEY,
	request_hash BLOB NOT NULL REFERENCES oauth_auth_approvals(request_hash) ON DELETE CASCADE,
	expires_at TEXT NOT NULL,
	consumed_at TEXT
);`

// Open creates the tables in db and returns a Store. It limits db to one
// connection, so each transaction is serialized. Foreign keys are enforced on
// that connection. The caller owns db and must not raise its pool limit while
// the store is in use.
func Open(ctx context.Context, db *sql.DB) (*Store, error) {
	return newStore(ctx, db, time.Now)
}

func newStore(ctx context.Context, db *sql.DB, now func() time.Time) (*Store, error) {
	if db == nil {
		return nil, errors.New("database required")
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, err
	}
	return &Store{db: db, now: now}, nil
}

// Create records a new authorization request and returns its raw request ID.
// The ID is shown to the owner's browser once. Only its hash is stored.
func (s *Store) Create(ctx context.Context, req Request) (string, error) {
	if err := validateRequest(req); err != nil {
		return "", err
	}
	id, err := randomSecret()
	if err != nil {
		return "", err
	}
	now := s.now().UTC()
	_, err = s.db.ExecContext(ctx, `INSERT INTO oauth_auth_requests
		(request_hash, client_id, redirect_uri, code_challenge, scope, resource, state, expires_at, created_at)
		VALUES (?,?,?,?,?,?,?,?,?)`,
		hash(id), req.ClientID, req.RedirectURI, req.CodeChallenge, req.Scope, req.Resource, req.State,
		timestamp.Format(now.Add(requestTTL)), timestamp.Format(now))
	if err != nil {
		return "", err
	}
	return id, nil
}

// Approve records the owner's explicit approval of the accounts and issues a
// single-use authorization code. The raw code is returned once. Repeating an
// approval is refused.
func (s *Store) Approve(ctx context.Context, requestID, owner string, accounts []string) (string, error) {
	if requestID == "" || strings.TrimSpace(owner) == "" {
		return "", ErrInvalidInput
	}
	if err := validateAccounts(accounts); err != nil {
		return "", err
	}
	accountsJSON, err := json.Marshal(accounts)
	if err != nil {
		return "", err
	}
	code, err := randomSecret()
	if err != nil {
		return "", err
	}
	now := s.now().UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var expires string
	err = tx.QueryRowContext(ctx, `SELECT expires_at FROM oauth_auth_requests WHERE request_hash=?`, hash(requestID)).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if !now.Before(mustTime(expires)) {
		return "", ErrExpired
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO oauth_auth_approvals (request_hash, owner, accounts, approved_at) VALUES (?,?,?,?)`,
		hash(requestID), owner, string(accountsJSON), timestamp.Format(now))
	if err != nil {
		if isUnique(err) {
			return "", ErrAlreadyApproved
		}
		return "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO oauth_auth_codes (code_hash, request_hash, expires_at) VALUES (?,?,?)`,
		hash(code), hash(requestID), timestamp.Format(now.Add(codeTTL)))
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return code, nil
}

// Deny removes an unapproved request. Denying a request that was already
// approved also removes its approval and code.
func (s *Store) Deny(ctx context.Context, requestID string) error {
	if requestID == "" {
		return ErrInvalidInput
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM oauth_auth_requests WHERE request_hash=?`, hash(requestID))
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// Describe returns a pending request so the consent page can show what it is
// approving and where the browser returns afterwards. It returns ErrNotFound for
// an unknown request and ErrExpired once the request aged out.
func (s *Store) Describe(ctx context.Context, requestID string) (Request, error) {
	if requestID == "" {
		return Request{}, ErrInvalidInput
	}
	var clientID, redirect, challenge, scope, resource, state, expires string
	err := s.db.QueryRowContext(ctx, `SELECT client_id, redirect_uri, code_challenge, scope, resource, state, expires_at
		FROM oauth_auth_requests WHERE request_hash=?`, hash(requestID)).
		Scan(&clientID, &redirect, &challenge, &scope, &resource, &state, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, err
	}
	if !s.now().UTC().Before(mustTime(expires)) {
		return Request{}, ErrExpired
	}
	return Request{ClientID: clientID, RedirectURI: redirect, CodeChallenge: challenge, Scope: scope, Resource: resource, State: state}, nil
}

// Consume checks a code against its request and marks it used. It succeeds
// once. The check and the update run in one transaction, and the update is
// conditional on the code being unused, so concurrent consumers cannot both win.
// Failed checks leave the code unused, so an attacker cannot burn it by guessing.
func (s *Store) Consume(ctx context.Context, code, clientID, redirectURI, verifier string) (Grant, error) {
	if code == "" || clientID == "" || redirectURI == "" {
		return Grant{}, ErrInvalidInput
	}
	now := s.now().UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Grant{}, err
	}
	defer tx.Rollback()

	var (
		reqClient, reqRedirect, challenge, scope, resource string
		owner, accountsJSON, codeExpires                   string
		consumed                                           sql.NullString
	)
	err = tx.QueryRowContext(ctx, `SELECT r.client_id, r.redirect_uri, r.code_challenge, r.scope, r.resource,
			a.owner, a.accounts, c.expires_at, c.consumed_at
		FROM oauth_auth_codes c
		JOIN oauth_auth_approvals a ON a.request_hash = c.request_hash
		JOIN oauth_auth_requests r ON r.request_hash = c.request_hash
		WHERE c.code_hash = ?`, hash(code)).
		Scan(&reqClient, &reqRedirect, &challenge, &scope, &resource, &owner, &accountsJSON, &codeExpires, &consumed)
	if errors.Is(err, sql.ErrNoRows) {
		return Grant{}, ErrInvalidCode
	}
	if err != nil {
		return Grant{}, err
	}
	if consumed.Valid {
		return Grant{}, ErrCodeUsed
	}
	if !now.Before(mustTime(codeExpires)) {
		return Grant{}, ErrExpired
	}
	if subtle.ConstantTimeCompare([]byte(reqClient), []byte(clientID)) != 1 ||
		subtle.ConstantTimeCompare([]byte(reqRedirect), []byte(redirectURI)) != 1 {
		return Grant{}, ErrMismatch
	}
	if !verifierMatches(verifier, challenge) {
		return Grant{}, ErrMismatch
	}
	res, err := tx.ExecContext(ctx, `UPDATE oauth_auth_codes SET consumed_at=? WHERE code_hash=? AND consumed_at IS NULL`,
		timestamp.Format(now), hash(code))
	if err != nil {
		return Grant{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return Grant{}, err
	}
	if n != 1 {
		return Grant{}, ErrCodeUsed
	}
	var accounts []string
	if err := json.Unmarshal([]byte(accountsJSON), &accounts); err != nil {
		return Grant{}, fmt.Errorf("stored accounts are invalid: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Grant{}, err
	}
	return Grant{ClientID: reqClient, RedirectURI: reqRedirect, Owner: owner, Accounts: accounts, Scope: scope, Resource: resource}, nil
}

func validateRequest(req Request) error {
	if !clientIDPattern.MatchString(req.ClientID) {
		return ErrInvalidInput
	}
	if err := validateRedirect(req.RedirectURI); err != nil {
		return err
	}
	if len(req.CodeChallenge) != challengeLength {
		return ErrInvalidInput
	}
	if raw, err := base64.RawURLEncoding.DecodeString(req.CodeChallenge); err != nil || len(raw) != sha256.Size {
		return ErrInvalidInput
	}
	if len(req.Scope) > maxScopeBytes || hasControl(req.Scope) {
		return ErrInvalidInput
	}
	if len(req.State) > maxStateBytes || hasControl(req.State) {
		return ErrInvalidInput
	}
	if err := validateResource(req.Resource); err != nil {
		return err
	}
	return nil
}

func validateRedirect(raw string) error {
	if raw == "" || len(raw) > maxURILength {
		return ErrInvalidInput
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.Host == "" || u.Fragment != "" || u.User != nil {
		return ErrInvalidInput
	}
	switch {
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && isLoopback(u.Hostname()):
		return nil
	}
	return ErrInvalidInput
}

// validateResource requires an absolute resource URL without a query or
// fragment. A public origin must be https; a loopback origin may be http so the
// local trial the server allows elsewhere can complete an authorization.
func validateResource(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || len(raw) > maxURILength {
		return ErrInvalidInput
	}
	switch {
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && isLoopback(u.Hostname()):
		return nil
	}
	return ErrInvalidInput
}

func validateAccounts(accounts []string) error {
	if len(accounts) == 0 || len(accounts) > maxAccounts {
		return ErrInvalidInput
	}
	seen := map[string]bool{}
	for _, a := range accounts {
		if !accountPattern.MatchString(a) || seen[a] {
			return ErrInvalidInput
		}
		seen[a] = true
	}
	return nil
}

// verifierMatches checks an RFC 7636 verifier against the stored S256 challenge
// in constant time.
func verifierMatches(verifier, challenge string) bool {
	if len(verifier) < minVerifierLen || len(verifier) > maxVerifierLen || !verifierPattern.MatchString(verifier) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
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
		// Stored values are written by this package, so a parse failure is corruption.
		// Treat it as expired so the request fails closed.
		return time.Time{}
	}
	return t
}

func hasControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func isLoopback(host string) bool {
	host = strings.ToLower(host)
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}
