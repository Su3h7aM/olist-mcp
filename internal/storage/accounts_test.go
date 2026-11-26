package storage

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAccountBySlugPostgres(t *testing.T) {
	dsn := os.Getenv("GATEWAY_TEST_DSN")
	if dsn == "" {
		t.Skip("GATEWAY_TEST_DSN is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	slug := "lookup_" + strings.ToLower(rand.Text()[:8])
	// An account with no credential and no key shows that the lookup needs none.
	if _, err := pool.Exec(ctx, "INSERT INTO accounts(slug,name) VALUES($1,'Fictional')", slug); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM accounts WHERE slug=$1", slug) })

	s := New(pool, nil)
	a, err := s.AccountBySlug(ctx, slug)
	if err != nil || a.Slug != slug || a.ID == "" || a.Name != "Fictional" || a.Status != "pending_authorization" {
		t.Fatalf("account = %+v, %v", a, err)
	}
	if _, err := s.AccountBySlug(ctx, slug+"_none"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown slug: %v", err)
	}
}
