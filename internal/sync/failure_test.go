package sync

import (
	"errors"
	"net/http"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
)

func TestObservationFailureClassifiesForbidden(t *testing.T) {
	for _, tc := range []struct {
		status      int
		unavailable bool
	}{
		{http.StatusForbidden, true}, {http.StatusBadRequest, false}, {http.StatusInternalServerError, false},
	} {
		err := observationFailure(errUpstreamStatus, "", &olist.Response{Status: tc.status}, 0, nil)
		if got := errors.Is(err, jobs.ErrResourceUnavailable); got != tc.unavailable {
			t.Errorf("status %d: unavailable = %t", tc.status, got)
		}
	}
}
