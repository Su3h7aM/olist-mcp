package storage

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/keyring"
)

func TestPostgres(t *testing.T) {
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
	if err = Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "keys")
	if err = os.WriteFile(path, []byte(`{"active":"one","keys":{"one":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}}`), 0600); err != nil {
		t.Fatal(err)
	}
	keys, err := keyring.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s := New(pool, keys)
	slug := fmt.Sprintf("test_%x", rand.Text()[:8])
	a, err := s.Add(ctx, slug, "Fictional", "client", []byte("fake secret"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM client_credentials WHERE account_id=$1", a.ID)
		_, _ = pool.Exec(context.Background(), "DELETE FROM accounts WHERE id=$1", a.ID)
	})
	if _, err = s.Add(ctx, slug, "Other", "client", []byte("fake secret")); err == nil || !strings.Contains(err.Error(), "slug already exists") {
		t.Fatalf("duplicate slug: %v", err)
	}
	var columns SealedColumns
	if err = pool.QueryRow(ctx, "SELECT secret_key_id,secret_nonce,secret_ciphertext FROM client_credentials WHERE account_id=$1", a.ID).Scan(columns.Destinations()...); err != nil {
		t.Fatal(err)
	}
	plain, err := s.Open(a.ID, FieldClientSecret, columns)
	if err != nil || string(plain) != "fake secret" {
		t.Fatal("cannot open secret", err)
	}
	readOnly := New(pool, nil)
	if _, err := readOnly.Add(ctx, "no_key", "Name", "client", []byte("secret")); err == nil {
		t.Fatal("missing keyring accepted")
	}
	list, err := readOnly.List(ctx)
	if err != nil {
		t.Fatalf("list: %v %v", list, err)
	}
	found := false
	for _, item := range list {
		if item.ID == a.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("account not listed")
	}
	if err = readOnly.Disable(ctx, a.Slug); err != nil {
		t.Fatal(err)
	}
	list, err = s.List(ctx)
	if err != nil {
		t.Fatal("disable failed", err)
	}
	found = false
	for _, item := range list {
		if item.ID == a.ID && item.Status == "disabled" {
			found = true
		}
	}
	if !found {
		t.Fatal("disabled status missing")
	}
}
