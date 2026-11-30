//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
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

// The migration tests can run alone without creating a migrated template.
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

func TestDatabaseRunReapsAbandonedDatabases(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set: the integration tests need PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), wait)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	t.Cleanup(admin.Close)

	liveDSN := testdb.Create(t, ctx, dsn)
	abandoned, err := testdb.Start(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	stale, createErr := abandoned.New(ctx)
	// Release the session as PostgreSQL would after a worker exits early.
	closeErr := abandoned.Close()
	if createErr != nil {
		t.Fatal(createErr)
	}
	staleName := databaseName(t, stale.DSN())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{staleName}.Sanitize()); err != nil {
			t.Error(err)
		}
	})
	if closeErr != nil {
		t.Fatal(closeErr)
	}

	next, err := testdb.Start(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := next.Close(); err != nil {
			t.Error(err)
		}
	}()

	for _, check := range []struct {
		name string
		want bool
	}{
		{staleName, false},
		{databaseName(t, liveDSN), true},
	} {
		var exists bool
		if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)`, check.name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists != check.want {
			t.Errorf("database %s exists: got %t, want %t", check.name, exists, check.want)
		}
	}
}

func databaseName(t *testing.T, dsn string) string {
	t.Helper()
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	return config.ConnConfig.Database
}
