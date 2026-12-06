//go:build integration

package integration

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// observe reserves a revision and runs one writer in its own transaction, the
// way the sync runs it.
func observe(t *testing.T, pool *pgxpool.Pool, apply func(ctx context.Context, tx pgx.Tx, revision int64) error) int64 {
	t.Helper()
	ctx := t.Context()
	revision, err := replica.ReserveRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return apply(ctx, tx, revision) }); err != nil {
		t.Fatal(err)
	}
	return revision
}

// storeDetail returns the detail store of a registered resource.
func storeDetail(t *testing.T, resource string) func(context.Context, replica.Tx, string, int64, int64, []byte) error {
	t.Helper()
	spec, ok := replica.ResourceByName(resource)
	if !ok || spec.Detail.Store == nil {
		t.Fatalf("%s has no detail store", resource)
	}
	return spec.Detail.Store
}

func reserve(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	revision, err := replica.ReserveRevision(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	return revision
}

func inTx(t *testing.T, pool *pgxpool.Pool, apply func(ctx context.Context, tx pgx.Tx) error) {
	t.Helper()
	ctx := t.Context()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return apply(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
}
