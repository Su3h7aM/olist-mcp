//go:build integration

package integration

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestMirrorLogsReplicaReadFailureBeforeFallback(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.contractContactsProducts = true
	g := e.start()
	company := companies[0]
	g.authorize(company)
	g.get(company, "/contatos")
	if _, err := e.pool.Exec(t.Context(), `ALTER TABLE replica.list_items RENAME TO fake_private_database_error`); err != nil {
		t.Fatal(err)
	}
	// Hold up Olist so that the warning must be observable before the answer.
	for len(e.olist.arrived) > 0 {
		<-e.olist.arrived
	}
	release := make(chan struct{})
	e.olist.script(company, fault{hang: true, release: release})
	done := make(chan response, 1)
	go func() { done <- g.get(company, "/contatos?situacao=B") }()
	var lines []map[string]any
	select {
	case <-e.olist.arrived:
		lines = e.logs.entries(t, "replica read failed")
	case <-time.After(wait):
	}
	close(release)
	got := <-done
	if got.status != http.StatusOK || len(lines) != 1 || lines[0]["request_id"] != got.header.Get("X-Request-Id") || lines[0]["level"] != "WARN" {
		t.Fatalf("fallback returned HTTP %d and warning lines %v", got.status, lines)
	}
	log := e.logs.String()
	for _, secret := range []string{"situacao=B", "list_items", "fake_private_database_error", "Contact 1 of " + company, e.serviceToken} {
		if strings.Contains(log, secret) {
			t.Error("replica failure log holds request or database data")
		}
	}
}
