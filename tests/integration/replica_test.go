//go:build integration

package integration

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	firstReplicaAccount  = "a1000000-1234-4567-89ab-123456789abc"
	secondReplicaAccount = "b2000000-1234-4567-89ab-123456789abc"
)

func requireReplicaSQLState(t *testing.T, err error, state string) *pgconn.PgError {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != state {
		t.Fatalf("expected SQLSTATE %s, got %v", state, err)
	}
	return pgErr
}
