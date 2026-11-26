package server

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/proxy"
)

// readyTimeout limits one readiness check, so that a probe always gets an
// answer.
const readyTimeout = 2 * time.Second

// Check reports whether a dependency of the gateway works.
type Check func(context.Context) error

// healthy answers the liveness probe: the process serves requests.
func healthy(w http.ResponseWriter, _ *http.Request) { writeStatus(w, http.StatusOK, "ok") }

// ready answers the readiness probe. It depends on the database only, never on
// the authorization of an account (D0038).
func ready(check Check) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyTimeout)
		defer cancel()
		if err := check(ctx); err != nil {
			Report(r.Context(), proxy.Report{Cause: err})
			writeStatus(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		writeStatus(w, http.StatusOK, "ok")
	})
}

// writeStatus writes the body of a probe. It holds no data of an account.
func writeStatus(w http.ResponseWriter, code int, status string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	// A write error means that the caller is gone. There is no one to tell.
	_, _ = io.WriteString(w, `{"status":"`+status+`"}`+"\n")
}
