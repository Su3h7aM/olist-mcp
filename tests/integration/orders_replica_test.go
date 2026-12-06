//go:build integration

package integration

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func newOrderReplicaPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	ctx := t.Context()
	pool := openMigratedPool(t, ctx)
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	return pool
}
