package testdb

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const idLength = 12

var runDatabaseSuffix = regexp.MustCompile(`^([a-z2-7]{12})_[a-z2-7]{12}$`)

// Run holds a session lock for as long as any of its databases can be used.
// The server releases the lock if the worker dies.
type Run struct {
	admin *pgxpool.Pool
	lock  *pgx.Conn
	url   url.URL
	name  string
}

func Start(ctx context.Context, dsn string) (*Run, error) {
	databaseURL, err := url.Parse(dsn)
	if err != nil {
		return nil, errors.New("GATEWAY_TEST_DSN is not valid")
	}
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, errors.New("GATEWAY_TEST_DSN is not valid")
	}
	// One connection holds the session lock. Keep capacity for database DDL.
	lock, err := pgx.ConnectConfig(ctx, admin.Config().ConnConfig)
	if err != nil {
		admin.Close()
		return nil, errors.New("cannot connect to GATEWAY_TEST_DSN")
	}
	run := &Run{admin: admin, lock: lock, url: *databaseURL}
	if err := run.prepare(ctx); err != nil {
		return nil, errors.Join(err, run.Close())
	}
	return run, nil
}

func (run *Run) prepare(ctx context.Context) error {
	// Session advisory locks belong to the connected database. Scope names to
	// its OID so workers using different admin databases cannot reap each other.
	var oid uint32
	if err := run.lock.QueryRow(ctx, `SELECT oid FROM pg_database WHERE datname = current_database()`).Scan(&oid); err != nil {
		return err
	}
	prefix := fmt.Sprintf("gateway_it_run_%d_", oid)
	run.name = prefix + randomID()
	if _, err := run.lock.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, run.name); err != nil {
		return err
	}
	rows, err := run.lock.Query(ctx, `SELECT datname::text FROM pg_database
 WHERE starts_with(datname::text, $1) AND datname <> current_database() AND NOT datistemplate
 AND pg_stat_get_db_numbackends(oid) = 0
 AND datdba = (SELECT oid FROM pg_roles WHERE rolname = current_user)`, prefix)
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	staleCandidates := make(map[string][]string)
	for _, name := range names {
		if match := runDatabaseSuffix.FindStringSubmatch(strings.TrimPrefix(name, prefix)); match != nil {
			owner := prefix + match[1]
			staleCandidates[owner] = append(staleCandidates[owner], name)
		}
	}
	for owner, databases := range staleCandidates {
		if err := run.reap(ctx, owner, databases); err != nil {
			return err
		}
	}
	return nil
}

func (run *Run) reap(ctx context.Context, owner string, databases []string) error {
	var acquired bool
	if err := run.lock.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1, 0))`, owner).Scan(&acquired); err != nil || !acquired {
		return err
	}
	for _, name := range databases {
		// DROP without FORCE also protects a database opened after the scan.
		if _, err := run.lock.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()); err != nil {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "55006" {
				return err
			}
		}
	}
	_, err := run.lock.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, owner)
	return err
}

// Close releases the lock. Call it after the worker has dropped its databases.
func (run *Run) Close() error {
	defer run.admin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := run.lock.Exec(ctx, `SELECT pg_advisory_unlock_all()`)
	return errors.Join(err, run.lock.Close(ctx))
}

func randomID() string { return strings.ToLower(rand.Text()[:idLength]) }
