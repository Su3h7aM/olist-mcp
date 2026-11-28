package testdb

import (
	"context"
	"crypto/rand"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Create returns the DSN of a database that is private to the test.
func Create(t *testing.T, ctx context.Context, dsn string) string {
	t.Helper()
	databaseURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("GATEWAY_TEST_DSN is not valid")
	}
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("GATEWAY_TEST_DSN is not valid")
	}
	t.Cleanup(admin.Close)
	name := "gateway_it_" + strings.ToLower(rand.Text()[:12])
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	databaseURL.Path = "/" + name
	return databaseURL.String()
}
