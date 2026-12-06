//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/tests/integration/testdb"
)

var (
	migratedTemplate *testdb.Database
	databaseRun      *testdb.Run
	startRunOnce     sync.Once
	startRunErr      error
)

func startDatabaseRun(dsn string) error {
	startRunOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		databaseRun, startRunErr = testdb.Start(ctx, dsn)
	})
	return startRunErr
}

var migrateTemplate = sync.OnceValue(func() error {
	if err := startDatabaseRun(os.Getenv("GATEWAY_TEST_DSN")); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	db, err := databaseRun.New(ctx)
	if err != nil {
		return err
	}
	migratedTemplate = db
	pool, err := pgxpool.New(ctx, db.DSN())
	if err != nil {
		return err
	}
	// PostgreSQL can clone the template only after this pool closes.
	defer pool.Close()
	return storage.Migrate(ctx, pool)
})

func TestMain(m *testing.M) {
	code := m.Run()
	if migratedTemplate != nil {
		if err := migratedTemplate.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "drop integration template:", err)
			code = 1
		}
	}
	if databaseRun != nil {
		if err := databaseRun.Close(); err != nil {
			fmt.Fprintln(os.Stderr, "close integration database run:", err)
			code = 1
		}
	}
	os.Exit(code)
}

func createMigratedDatabase(t *testing.T, ctx context.Context) string {
	t.Helper()
	if os.Getenv("GATEWAY_TEST_DSN") == "" {
		t.Skip("GATEWAY_TEST_DSN is not set: the integration tests need PostgreSQL")
	}
	if err := migrateTemplate(); err != nil {
		t.Fatalf("migrate integration template: %v", err)
	}
	return migratedTemplate.Clone(t, ctx)
}

func openMigratedPool(t *testing.T, ctx context.Context) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(ctx, createMigratedDatabase(t, ctx))
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	t.Cleanup(pool.Close)
	return pool
}

func migrationNames(t *testing.T, ctx context.Context, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(ctx, "SELECT name FROM schema_migrations ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// TestMigrateFreshDatabase proves that an empty database receives the whole
// schema from the initial migration and that a second run changes nothing.
func TestMigrateFreshDatabase(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, createDatabase(t, ctx, dsn))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	for range 2 {
		if err := storage.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	if names := migrationNames(t, ctx, pool); !slices.Equal(names[:1], []string{"001_initial_schema.sql"}) {
		t.Fatalf("migrations = %v, want 001_initial_schema.sql first", names)
	}
	var orders bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('replica.orders') IS NOT NULL").Scan(&orders); err != nil || !orders {
		t.Fatalf("replica.orders exists = %v, err = %v", orders, err)
	}
}

// TestMigrateAdoptsPilotDatabase proves that the pilot database, which already
// holds the schema from migrations 001..085, records the initial migration
// without running it again, and that older databases are refused unchanged.
func TestMigrateAdoptsPilotDatabase(t *testing.T) {
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, createMigratedDatabase(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	// A pilot history ends at 085 and has no name of the initial migration.
	history := func(names ...string) {
		t.Helper()
		if _, err := pool.Exec(ctx, "TRUNCATE schema_migrations"); err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if _, err := pool.Exec(ctx, "INSERT INTO schema_migrations(name) VALUES($1)", name); err != nil {
				t.Fatal(err)
			}
		}
	}

	history("001_initial.sql", "084_replica_dependency_probes.sql")
	err = storage.Migrate(ctx, pool)
	if !errors.Is(err, storage.ErrUnsupportedSchema) {
		t.Fatalf("pre-085 database: err = %v, want ErrUnsupportedSchema", err)
	}
	if names := migrationNames(t, ctx, pool); len(names) != 2 {
		t.Fatalf("refused database changed: %v", names)
	}

	history("001_initial.sql", "085_clean_code_lookup_placeholders.sql")
	// Running the initial DDL on this database fails: replica already exists.
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	names := migrationNames(t, ctx, pool)
	if !slices.Contains(names, "001_initial_schema.sql") || !slices.Contains(names, "085_clean_code_lookup_placeholders.sql") {
		t.Fatalf("migrations = %v, want the pilot history and 001_initial_schema.sql", names)
	}
}
