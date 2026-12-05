//go:build integration

package integration

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

const (
	firstReplicaAccount  = "a1000000-1234-4567-89ab-123456789abc"
	secondReplicaAccount = "b2000000-1234-4567-89ab-123456789abc"
)

const replicaFixture = `
CREATE TABLE replica.fixture_parent (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 olist_id bigint NOT NULL,
 raw jsonb NOT NULL,
 synced_at timestamptz NOT NULL DEFAULT now(),
 olist_updated_at timestamptz,
 deleted_at timestamptz,
 revision bigint NOT NULL,
 UNIQUE (account_id, olist_id),
 UNIQUE (account_id, id)
);
CREATE TABLE replica.fixture_child (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 account_id uuid NOT NULL REFERENCES accounts(id),
 parent_id bigint NOT NULL,
 ordinal integer NOT NULL,
 quantity bigint NOT NULL,
 raw jsonb NOT NULL,
 UNIQUE (parent_id, ordinal),
 FOREIGN KEY (account_id, parent_id) REFERENCES replica.fixture_parent(account_id, id)
);
SELECT replica.protect_table('replica.fixture_parent');
SELECT replica.protect_table('replica.fixture_child');
`

func TestReplicaFoundation(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := t.Context()
	config, err := pgxpool.ParseConfig(createDatabase(t, ctx, dsn))
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, replicaFixture); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id, slug, name) VALUES ($1, 'first', 'First'), ($2, 'second', 'Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `
	 INSERT INTO replica.fixture_parent (account_id, olist_id, raw, revision)
	 SELECT id, 42, '{}', nextval('replica.observation_revision') FROM accounts;
	 INSERT INTO replica.fixture_child (account_id, parent_id, ordinal, quantity, raw)
	 SELECT account_id, id, 1, 1, '{}' FROM replica.fixture_parent;
	 INSERT INTO replica_coverage (account_id, resource, initial_load_done, list_observed_at, lag, last_error)
	 SELECT id, 'fixture', true, now(), interval '1 second', NULL FROM accounts;
	`); err != nil {
		t.Fatal(err)
	}
	t.Run("isolation", func(t *testing.T) { testReplicaIsolation(t, pool) })
	t.Run("privileges", func(t *testing.T) { testReplicaPrivileges(t, pool) })
	t.Run("references", func(t *testing.T) { testReplicaReferences(t, pool) })
	t.Run("observations", func(t *testing.T) { testReplicaObservations(t, pool) })
}

func testReplicaIsolation(t *testing.T, pool *pgxpool.Pool) {
	ctx := t.Context()
	assertVisible := func(t *testing.T, tx pgx.Tx, want []string) {
		t.Helper()
		for _, query := range []string{
			`SELECT account_id::text FROM replica.fixture_parent WHERE olist_id = 42 ORDER BY account_id`,
			`SELECT account_id::text FROM replica.fixture_child ORDER BY account_id`,
			`SELECT p.account_id::text FROM replica.fixture_parent p JOIN replica.fixture_child c ON c.parent_id = p.id GROUP BY p.account_id HAVING count(*) = 1 ORDER BY p.account_id`,
		} {
			rows, err := tx.Query(ctx, query)
			if err != nil {
				t.Fatal(err)
			}
			got, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("%s: accounts %v, want %v: %v", query, got, want, err)
			}
		}
	}
	assertUnset := func() {
		t.Helper()
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE gateway_replica_reader"); err != nil {
			t.Fatal(err)
		}
		assertVisible(t, tx, nil)
	}
	assertUnset()
	for _, test := range []struct {
		name string
		ids  []string
	}{
		{"empty", nil},
		{"first", []string{firstReplicaAccount}},
		{"both", []string{firstReplicaAccount, secondReplicaAccount}},
		{"second", []string{secondReplicaAccount}},
	} {
		t.Run(test.name, func(t *testing.T) {
			tx, err := replica.BeginRead(ctx, pool, test.ids)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			assertVisible(t, tx, test.ids)
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
	assertUnset()
	if _, err := replica.BeginRead(ctx, pool, []string{"invalid-uuid"}); err == nil {
		t.Fatal("read scope accepted an invalid account ID")
	}
	assertUnset()
}

func testReplicaPrivileges(t *testing.T, pool *pgxpool.Pool) {
	ctx := t.Context()
	for _, query := range []string{
		"SELECT * FROM accounts",
		"SELECT * FROM oauth_tokens",
		"SELECT * FROM client_credentials",
		"SELECT * FROM credentials",
		"SELECT * FROM replica_coverage",
		"SELECT raw FROM replica.fixture_parent",
		"SELECT raw FROM replica.fixture_child",
		"DELETE FROM replica.fixture_parent",
		"CREATE TABLE replica.fixture_denied (id bigint)",
		"SELECT nextval('replica.observation_revision')",
	} {
		t.Run(query, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE gateway_replica_reader"); err != nil {
				t.Fatal(err)
			}
			_, err = tx.Exec(ctx, query)
			requireReplicaSQLState(t, err, "42501")
		})
	}
	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var readOnly bool
	if err := tx.QueryRow(ctx, "SELECT current_setting('transaction_read_only')::boolean").Scan(&readOnly); err != nil || !readOnly {
		t.Fatalf("read-only transaction: %v, %v", readOnly, err)
	}
}

func testReplicaReferences(t *testing.T, pool *pgxpool.Pool) {
	for _, query := range []string{
		`INSERT INTO replica.fixture_child (account_id, parent_id, ordinal, quantity, raw)
		 SELECT $1, id, 2, 1, '{}' FROM replica.fixture_parent WHERE account_id = $2`,
		`UPDATE replica.fixture_child SET parent_id = (SELECT id FROM replica.fixture_parent WHERE account_id = $2), ordinal = 2
		 WHERE account_id = $1`,
	} {
		_, err := pool.Exec(t.Context(), query, firstReplicaAccount, secondReplicaAccount)
		requireReplicaSQLState(t, err, "23503")
	}
	_, err := pool.Exec(t.Context(), `UPDATE replica.fixture_parent SET account_id = $2 WHERE account_id = $1`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23514")
	_, err = pool.Exec(t.Context(), `INSERT INTO replica.fixture_child (account_id, parent_id, ordinal, quantity, raw) VALUES ($1, 99999, 2, 1, '{}')`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
}

func requireReplicaSQLState(t *testing.T, err error, state string) *pgconn.PgError {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != state {
		t.Fatalf("expected SQLSTATE %s, got %v", state, err)
	}
	return pgErr
}

func testReplicaObservations(t *testing.T, pool *pgxpool.Pool) {
	ctx := t.Context()
	reserve := func() int64 {
		t.Helper()
		var revision int64
		if err := pool.QueryRow(ctx, `SELECT nextval('replica.observation_revision')`).Scan(&revision); err != nil {
			t.Fatal(err)
		}
		return revision
	}
	first, second, third, noTime, staleTime := reserve(), reserve(), reserve(), reserve(), reserve()
	for _, test := range []struct {
		revision int64
		updated  any
		accepted bool
	}{
		{second, "2025-01-01", true},
		{third, "2025-01-02", true},
		{first, "2025-01-03", false},
		{third, "2025-01-02", false},
		{second, "2025-01-02", false},
		{noTime, nil, true},
		{staleTime, "2025-01-01", false},
	} {
		if got := replaceReplicaFixture(t, pool, test.revision, test.updated); got != test.accepted {
			t.Fatalf("revision %d accepted = %v, want %v", test.revision, got, test.accepted)
		}
	}
	var revision, quantity int64
	var keptTimestamp bool
	err := pool.QueryRow(ctx, `SELECT p.revision, c.quantity, p.olist_updated_at = '2025-01-02'::timestamptz
	 FROM replica.fixture_parent p JOIN replica.fixture_child c ON c.parent_id = p.id WHERE p.account_id = $1`,
		firstReplicaAccount).Scan(&revision, &quantity, &keptTimestamp)
	if err != nil || revision != noTime || quantity != noTime || !keptTimestamp {
		t.Fatalf("stored revision %d, child quantity %d, kept upstream time %v: %v", revision, quantity, keptTimestamp, err)
	}
}

func replaceReplicaFixture(t *testing.T, pool *pgxpool.Pool, revision int64, updated any) bool {
	t.Helper()
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	var id int64
	err = tx.QueryRow(ctx, `
	 INSERT INTO replica.fixture_parent AS p (account_id, olist_id, raw, olist_updated_at, revision)
	 VALUES ($1, 42, '{}', $2::text::timestamptz, $3)
	 ON CONFLICT (account_id, olist_id) DO UPDATE SET
	  raw = excluded.raw, synced_at = excluded.synced_at, deleted_at = excluded.deleted_at,
	  olist_updated_at = COALESCE(excluded.olist_updated_at, p.olist_updated_at), revision = excluded.revision
	 WHERE replica.observation_is_current(p.revision, excluded.revision, p.olist_updated_at, excluded.olist_updated_at)
	 RETURNING id`, firstReplicaAccount, updated, revision).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM replica.fixture_child WHERE parent_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO replica.fixture_child (account_id, parent_id, ordinal, quantity, raw) VALUES ($1, $2, 1, $3, '{}')`, firstReplicaAccount, id, revision); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return true
}
