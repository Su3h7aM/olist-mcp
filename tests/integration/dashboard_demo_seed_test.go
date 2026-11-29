//go:build integration

package integration

import (
	"crypto/rand"
	"encoding/base64"
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/keyring"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	"github.com/Su3h7aM/olist-mcp/tests/dashboarddemo/fixture"
)

func TestDashboardDemoSeed(t *testing.T) {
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
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var key [32]byte
	rand.Read(key[:])
	keys, err := keyring.Parse("test:" + base64.StdEncoding.EncodeToString(key[:]))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.Seed(ctx, pool, storage.New(pool, keys)); err != nil {
		t.Fatal(err)
	}

	var synced []string
	for _, spec := range replica.Registry() {
		if spec.ListOperation != "" {
			synced = append(synced, spec.Name)
		}
	}
	slices.Sort(synced)
	want := map[string][]string{
		"central": synced, "riverside": synced, "south": synced,
		"east":   {"contacts", "orders", "payables", "products", "receivables"},
		"valley": {"contacts", "orders", "products", "receivables"},
		"north":  nil, "north_annex": nil, "west": nil,
	}
	rows, err := pool.Query(ctx, `SELECT a.slug, COALESCE(
 array_agg(c.resource ORDER BY c.resource COLLATE "C") FILTER (WHERE c.resource IS NOT NULL), '{}')
 FROM accounts a LEFT JOIN replica_coverage c ON c.account_id=a.id GROUP BY a.slug`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var slug string
		var coverage []string
		if err := rows.Scan(&slug, &coverage); err != nil {
			t.Fatal(err)
		}
		expected, ok := want[slug]
		if !ok {
			t.Errorf("unexpected demo account %q", slug)
		} else if !slices.Equal(coverage, expected) {
			t.Errorf("%s coverage = %v, want %v", slug, coverage, expected)
		}
		delete(want, slug)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for slug := range want {
		t.Errorf("missing demo account %q", slug)
	}
}
