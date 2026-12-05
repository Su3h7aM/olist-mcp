package sync

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestClassifyRowFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want rowFailureClass
	}{
		{"unavailable nested", &telemetry.Failure{Status: 200, Cause: &telemetry.Failure{Status: http.StatusForbidden, Cause: errors.New("forbidden")}}, unavailableResource},
		{"rate limit", &telemetry.Failure{Status: http.StatusTooManyRequests, Cause: errors.New("limited")}, retryJob},
		{"server", &telemetry.Failure{Status: http.StatusInternalServerError, Cause: errors.New("server")}, retryRow},
		{"decode", errors.New("bad detail"), retryRow},
		{"constraint", &pgconn.PgError{Code: "23514"}, retryRow},
		{"database down", &pgconn.PgError{Code: "08006"}, retryJob},
		{"canceled", context.Canceled, retryJob},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := classifyRowFailure(tc.err); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

func TestClassifyDependency(t *testing.T) {
	for status, want := range map[int]dependencyAnswer{
		http.StatusOK: dependencyLoaded, http.StatusNotFound: dependencyMissing, http.StatusForbidden: dependencyRefused,
		http.StatusBadRequest: dependencyFailed, http.StatusTooManyRequests: dependencyFailed, http.StatusInternalServerError: dependencyFailed,
	} {
		if got := classifyDependency(status); got != want {
			t.Errorf("status %d: answer = %v, want %v", status, got, want)
		}
	}
}
