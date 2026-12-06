//go:build integration

package integration

import (
	"context"
	"net/http"
	"testing"
)

// A browser that leaves cancels the queries of its request. That is no failure
// of the gateway.
func TestDashboardCallerThatLeaves(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	_, session := e.operator()

	// Only the Audit page reads this table here, so its request waits.
	lock, err := e.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.Background()) }()
	if _, err := lock.Exec(t.Context(), `LOCK TABLE admin_audit IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	ctx, leave := context.WithCancel(t.Context())
	defer leave()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.callback+"/audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: "gateway_session", Value: session})
	done := make(chan struct{})
	go func() {
		defer close(done)
		if res, err := client.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	eventuallyTrue(t, e.pool, "the audit query to wait", `SELECT EXISTS (SELECT FROM pg_stat_activity
 WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%admin_audit%' AND pid<>pg_backend_pid())`)
	leave()
	await(t, done)

	var line map[string]any
	eventually(t, "the request line", func() bool {
		for _, entry := range e.logs.entries(t, "request") {
			if entry["route"] == "dashboard" {
				line = entry
				return true
			}
		}
		return false
	})
	if line["status"] != float64(499) || line["level"] != "INFO" {
		t.Fatalf("status %v at level %v, want 499 at INFO", line["status"], line["level"])
	}
}
