package sync

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

func TestClassifyRequest(t *testing.T) {
	answer := func(status int) *olist.Response { return &olist.Response{Status: status} }
	// The shape of a failure of the sync lane of the proxy.
	failed := func(status int, cause error) error {
		return &telemetry.Failure{Status: status, Cause: telemetry.WrapCause("Olist read failed", cause)}
	}
	refused := errors.New("fictional refusal")
	for _, tc := range []struct {
		name string
		res  *olist.Response
		err  error
		want requestOutcome
	}{
		{"success", answer(http.StatusOK), nil, requestServed},
		{"missing record", answer(http.StatusNotFound), nil, requestServed},
		{"refused record", answer(http.StatusForbidden), nil, requestServed},
		{"rejected request", answer(http.StatusBadRequest), nil, requestServed},
		{"server error response", answer(http.StatusBadGateway), nil, requestUnserved},
		{"server error failure", nil, failed(http.StatusServiceUnavailable, refused), requestUnserved},
		{"transport", nil, failed(0, fmt.Errorf("fictional: %w", olist.ErrTransport)), requestUnserved},
		{"timeout", nil, failed(0, olist.ErrTimeout), requestUnserved},
		{"broken body", nil, failed(http.StatusOK, olist.ErrTransport), requestUnserved},
		{"rejected token", nil, failed(http.StatusUnauthorized, refused), requestServed},
		{"rate limit response", answer(http.StatusTooManyRequests), nil, requestSilent},
		{"rate limit failure", nil, failed(http.StatusTooManyRequests, refused), requestSilent},
		{"budget wait", nil, failed(http.StatusServiceUnavailable, &jobs.Deferral{}), requestSilent},
		{"account pause", nil, failed(0, jobs.ErrPauseAccount), requestSilent},
		{"stop", nil, context.Canceled, requestSilent},
		{"no token", nil, failed(0, refused), requestSilent},
	} {
		if got := classifyRequest(tc.res, tc.err); got != tc.want {
			t.Errorf("%s: outcome = %v, want %v", tc.name, got, tc.want)
		}
	}
}
