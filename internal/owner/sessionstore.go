package owner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/su3h7am/olist-mcp/internal/timestamp"
)

// Sessions persists owner sessions so a restart does not sign the owner out.
// Only a SHA-256 digest of each session ID is stored, in the control database.
type Sessions struct {
	db *sql.DB
}

// OpenSessions creates the session table in db. db must be non-nil and must
// already be restricted to one connection by the caller.
func OpenSessions(ctx context.Context, db *sql.DB) (*Sessions, error) {
	if db == nil {
		return nil, errors.New("owner session store: database required")
	}
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return nil, fmt.Errorf("owner session store: %w", err)
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS owner_sessions (session_hash TEXT PRIMARY KEY, csrf BLOB NOT NULL, expires_at TEXT NOT NULL)`); err != nil {
		return nil, fmt.Errorf("owner session store: %w", err)
	}
	return &Sessions{db: db}, nil
}

// Put stores or replaces the session with the given raw ID.
func (s *Sessions) Put(ctx context.Context, id string, csrf []byte, expires time.Time) error {
	if id == "" {
		return errors.New("owner session id required")
	}
	if len(id) > 128 {
		return errors.New("owner session id too long")
	}
	if len(csrf) != csrfTokenBytes {
		return errors.New("owner session csrf must be 32 bytes")
	}
	if !expires.After(time.Now()) {
		return errors.New("owner session expiry must be in the future")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO owner_sessions(session_hash, csrf, expires_at) VALUES(?,?,?) ON CONFLICT(session_hash) DO UPDATE SET csrf=excluded.csrf, expires_at=excluded.expires_at`,
		hashID(id), csrf, timestamp.Format(expires))
	if err != nil {
		return fmt.Errorf("owner session store: %w", err)
	}
	return nil
}

// Get returns the CSRF token and expiry for a live session. It returns
// ErrUnauthenticated for an unknown or expired session, and removes expired rows.
func (s *Sessions) Get(ctx context.Context, id string) (csrf []byte, expires time.Time, err error) {
	h := hashID(id)
	var raw []byte
	var expiresRaw string
	qerr := s.db.QueryRowContext(ctx, `SELECT csrf, expires_at FROM owner_sessions WHERE session_hash=?`, h).Scan(&raw, &expiresRaw)
	if errors.Is(qerr, sql.ErrNoRows) {
		return nil, time.Time{}, ErrUnauthenticated
	}
	if qerr != nil {
		return nil, time.Time{}, fmt.Errorf("owner session store: %w", qerr)
	}
	parsed, perr := time.Parse(time.RFC3339Nano, expiresRaw)
	if perr != nil {
		// Stored values are written by Put, so a parse failure is corruption.
		// Fail closed and remove the row.
		_ = s.deleteHash(ctx, h)
		return nil, time.Time{}, ErrUnauthenticated
	}
	if !time.Now().Before(parsed) {
		_ = s.deleteHash(ctx, h)
		return nil, time.Time{}, ErrUnauthenticated
	}
	out := make([]byte, len(raw))
	copy(out, raw)
	return out, parsed, nil
}

// Delete removes one session. Deleting an unknown session is not an error.
func (s *Sessions) Delete(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM owner_sessions WHERE session_hash=?`, hashID(id)); err != nil {
		return fmt.Errorf("owner session store: %w", err)
	}
	return nil
}

// Count returns the number of live sessions.
func (s *Sessions) Count(ctx context.Context, now time.Time) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT expires_at FROM owner_sessions`)
	if err != nil {
		return 0, fmt.Errorf("owner session store: %w", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return 0, fmt.Errorf("owner session store: %w", err)
		}
		exp, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			continue // corrupt row is not live
		}
		if now.Before(exp) {
			n++
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("owner session store: %w", err)
	}
	return n, nil
}

// DeleteExpired removes sessions expiring at or before now and returns how many
// were removed.
func (s *Sessions) DeleteExpired(ctx context.Context, now time.Time) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT session_hash, expires_at FROM owner_sessions`)
	if err != nil {
		return 0, fmt.Errorf("owner session store: %w", err)
	}
	var expired []string
	for rows.Next() {
		var h, raw string
		if err := rows.Scan(&h, &raw); err != nil {
			rows.Close()
			return 0, fmt.Errorf("owner session store: %w", err)
		}
		exp, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil || !now.Before(exp) {
			expired = append(expired, h)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("owner session store: %w", err)
	}
	rows.Close()
	removed := 0
	for _, h := range expired {
		if _, err := s.db.ExecContext(ctx, `DELETE FROM owner_sessions WHERE session_hash=?`, h); err != nil {
			return removed, fmt.Errorf("owner session store: %w", err)
		}
		removed++
	}
	return removed, nil
}

func (s *Sessions) deleteHash(ctx context.Context, h string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM owner_sessions WHERE session_hash=?`, h)
	if err != nil {
		return fmt.Errorf("owner session store: %w", err)
	}
	return nil
}
