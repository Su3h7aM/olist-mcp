package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"
)

func TestCanceledRequestIsNoServerError(t *testing.T) {
	canceled := func(ctx context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		return ctx, cancel
	}
	live := context.WithCancel
	expired := func(ctx context.Context) (context.Context, context.CancelFunc) {
		return context.WithDeadline(ctx, time.Now().Add(-time.Second))
	}
	wrapped := fmt.Errorf("read accounts: %w", context.Canceled)
	for _, test := range []struct {
		name    string
		request func(context.Context) (context.Context, context.CancelFunc)
		err     error
		status  int
	}{
		{"caller left", canceled, wrapped, statusClientClosedRequest},
		{"canceled work of a live request", live, wrapped, http.StatusInternalServerError},
		{"other failure while the caller left", canceled, errors.New("database down"), http.StatusInternalServerError},
		{"expired request", expired, context.DeadlineExceeded, http.StatusInternalServerError},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, store := newSyncFixture(t)
			store.err = test.err
			ctx, cancel := test.request(t.Context())
			defer cancel()
			req := newFormRequest(http.MethodGet, "/operator/sync", nil, f.session).WithContext(ctx)
			res := serve(f.handler, req)
			if res.Code != test.status {
				t.Fatalf("status = %d, want %d", res.Code, test.status)
			}
			if test.status == statusClientClosedRequest && res.Body.Len() != 0 {
				t.Fatalf("answer to a caller that left: %q", res.Body.String())
			}
		})
	}
}
