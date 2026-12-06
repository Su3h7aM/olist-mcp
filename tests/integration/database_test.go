//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"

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
