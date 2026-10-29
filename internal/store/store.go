// Package store implements the account-scoped local mirror.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/su3h7am/olist-mcp/migrations"
	_ "modernc.org/sqlite"
)

// Store keeps writes and reads on separate connections. The writer is a single
// connection, which serializes writes and keeps foreign keys on. Reads use a
// small read-only pool: in WAL mode a reader is never blocked by the writer, so
// an agent's lookup does not wait behind a sync that is busy saving records.
type Store struct {
	db *sql.DB // single writer
	ro *sql.DB // read-only pool
}
type Record struct {
	AccountID  string
	Resource   string
	RemoteID   string
	Payload    json.RawMessage
	ObservedAt time.Time
}

func Open(ctx context.Context, path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// One physical connection ensures foreign keys and serializes writes.
	db.SetMaxOpenConns(1)
	fail := func(e error) (*Store, error) { db.Close(); return nil, e }
	if _, err = db.ExecContext(ctx, "PRAGMA foreign_keys=ON"); err != nil {
		return fail(err)
	}
	if _, err = db.ExecContext(ctx, "PRAGMA journal_mode=WAL"); err != nil {
		return fail(err)
	}
	var version int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fail(err)
	}
	if version > 1 {
		return fail(fmt.Errorf("unsupported database version %d", version))
	}
	if version == 0 {
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			return fail(e)
		}
		if _, e = tx.ExecContext(ctx, migrations.Initial); e == nil {
			_, e = tx.ExecContext(ctx, "PRAGMA user_version=1")
		}
		if e != nil {
			tx.Rollback()
			return fail(e)
		}
		if e = tx.Commit(); e != nil {
			return fail(e)
		}
	}
	// Opened after the schema exists, because a read-only connection cannot
	// create it.
	ro, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=busy_timeout(5000)"}).String())
	if err != nil {
		return fail(err)
	}
	ro.SetMaxOpenConns(4)
	if err = ro.PingContext(ctx); err != nil {
		ro.Close()
		return fail(fmt.Errorf("open read connection: %w", err))
	}
	return &Store{db: db, ro: ro}, nil
}
func (s *Store) Close() error { return errors.Join(s.ro.Close(), s.db.Close()) }
func (s *Store) PutAccount(ctx context.Context, id, name string) error {
	if id == "" || name == "" {
		return fmt.Errorf("account id and name are required")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO accounts(id,display_name) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET display_name=excluded.display_name`, id, name)
	return err
}
func (s *Store) Put(ctx context.Context, r Record) error {
	if r.AccountID == "" || r.Resource == "" || r.RemoteID == "" || !json.Valid(r.Payload) || r.ObservedAt.IsZero() {
		return fmt.Errorf("invalid record")
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO records(account_id,resource,remote_id,payload,observed_at) VALUES(?,?,?,?,?) ON CONFLICT(account_id,resource,remote_id) DO UPDATE SET payload=excluded.payload, observed_at=excluded.observed_at, deleted_at=NULL`, r.AccountID, r.Resource, r.RemoteID, string(r.Payload), r.ObservedAt.UTC().Format(time.RFC3339Nano))
	return err
}
func (s *Store) Get(ctx context.Context, account, resource, id string) (Record, error) {
	var r Record
	var payload, observed string
	err := s.ro.QueryRowContext(ctx, `SELECT account_id,resource,remote_id,payload,observed_at FROM records WHERE account_id=? AND resource=? AND remote_id=? AND deleted_at IS NULL`, account, resource, id).Scan(&r.AccountID, &r.Resource, &r.RemoteID, &payload, &observed)
	if err != nil {
		return r, err
	}
	r.Payload = json.RawMessage(payload)
	r.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
	return r, err
}

// List returns a bounded page for exactly one account and resource.
// Authorization must be enforced by the caller before using this method.
func (s *Store) List(ctx context.Context, account, resource string, limit, offset int) ([]Record, error) {
	if account == "" || resource == "" || limit < 1 || limit > 1000 || offset < 0 {
		return nil, fmt.Errorf("invalid list parameters")
	}
	rows, err := s.ro.QueryContext(ctx, `SELECT remote_id,payload,observed_at FROM records WHERE account_id=? AND resource=? AND deleted_at IS NULL ORDER BY remote_id LIMIT ? OFFSET ?`, account, resource, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Record, 0)
	for rows.Next() {
		var r Record
		var payload, observed string
		r.AccountID = account
		r.Resource = resource
		if err = rows.Scan(&r.RemoteID, &payload, &observed); err != nil {
			return nil, err
		}
		r.Payload = json.RawMessage(payload)
		r.ObservedAt, err = time.Parse(time.RFC3339Nano, observed)
		if err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

// Count returns how many live records the mirror holds for one account and
// resource. It reads on the read pool, so it is safe to call from a dashboard
// while a sync is writing.
func (s *Store) Count(ctx context.Context, account, resource string) (int, error) {
	var n int
	err := s.ro.QueryRowContext(ctx, `SELECT count(*) FROM records WHERE account_id=? AND resource=? AND deleted_at IS NULL`, account, resource).Scan(&n)
	return n, err
}
