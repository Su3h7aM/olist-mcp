package storage

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var ErrUserExists = errors.New("user already exists")

type DashboardUser struct {
	ID           string
	PasswordHash string
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash string, event AuditEvent) error {
	return s.audited(ctx, event, func(tx pgx.Tx, audit *AuditEvent) error {
		err := tx.QueryRow(ctx, `INSERT INTO dashboard_users(username,password_hash) VALUES($1,$2) RETURNING id::text`, username, passwordHash).Scan(&audit.Target)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrUserExists
		}
		return err
	})
}

func (s *Store) UserByName(ctx context.Context, username string) (DashboardUser, error) {
	var user DashboardUser
	err := s.pool.QueryRow(ctx, `SELECT id::text,password_hash FROM dashboard_users WHERE username=$1`, username).Scan(&user.ID, &user.PasswordHash)
	return user, noRows(err)
}

func (s *Store) ResetPassword(ctx context.Context, username, passwordHash string, event AuditEvent) error {
	return s.audited(ctx, event, func(tx pgx.Tx, audit *AuditEvent) error {
		err := tx.QueryRow(ctx, `UPDATE dashboard_users SET password_hash=$2 WHERE username=$1 RETURNING id::text`, username, passwordHash).Scan(&audit.Target)
		if err != nil {
			return noRows(err)
		}
		_, err = tx.Exec(ctx, `DELETE FROM dashboard_sessions WHERE user_id=$1`, audit.Target)
		return err
	})
}

func (s *Store) StartSession(ctx context.Context, user DashboardUser, previous, next []byte, now, expires, idleExpires time.Time, event AuditEvent) error {
	if idleExpires.After(expires) {
		idleExpires = expires
	}
	return s.audited(ctx, event, func(tx pgx.Tx, _ *AuditEvent) error {
		var userID string
		err := tx.QueryRow(ctx, `SELECT id::text FROM dashboard_users WHERE id=$1 AND password_hash=$2 FOR UPDATE`, user.ID, user.PasswordHash).Scan(&userID)
		if err != nil {
			return noRows(err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM dashboard_sessions WHERE session_hash=$1 OR expires_at <= $2 OR idle_expires_at <= $2`, previous, now); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO dashboard_sessions(session_hash,user_id,expires_at,idle_expires_at) VALUES($1,$2,$3,$4)`, next, userID, expires, idleExpires)
		return err
	})
}

func (s *Store) SessionUser(ctx context.Context, sessionHash []byte, now time.Time, idleTimeout, touchInterval time.Duration) (string, error) {
	var userID string
	var expiresAt, idleExpiresAt time.Time
	err := s.pool.QueryRow(ctx, `SELECT user_id::text,expires_at,idle_expires_at FROM dashboard_sessions
 WHERE session_hash=$1 AND expires_at > $2 AND idle_expires_at > $2`, sessionHash, now).Scan(&userID, &expiresAt, &idleExpiresAt)
	if err != nil {
		return "", noRows(err)
	}
	nextIdle := now.Add(idleTimeout)
	if nextIdle.After(expiresAt) {
		nextIdle = expiresAt
	}
	if nextIdle.Sub(idleExpiresAt) >= touchInterval || (nextIdle.Equal(expiresAt) && idleExpiresAt.Before(expiresAt)) {
		if _, err := s.pool.Exec(ctx, `UPDATE dashboard_sessions SET idle_expires_at=$2 WHERE session_hash=$1 AND idle_expires_at < $2`, sessionHash, nextIdle); err != nil {
			return "", err
		}
	}
	return userID, nil
}

func (s *Store) EndSession(ctx context.Context, sessionHash []byte, event AuditEvent) error {
	return s.audited(ctx, event, func(tx pgx.Tx, _ *AuditEvent) error {
		_, err := tx.Exec(ctx, `DELETE FROM dashboard_sessions WHERE session_hash=$1`, sessionHash)
		return err
	})
}

func noRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
