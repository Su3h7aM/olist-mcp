//go:build integration

package integration

import (
	"net/http"
	"testing"
)

func TestRejectedTokenRefresh(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	e.provider.revokeAccess("empresa_01")
	e.assertData(g.get("empresa_01", "/pedidos"), "empresa_01", "/pedidos")
	if got := e.provider.refreshCount(); got != 1 {
		t.Errorf("refresh calls = %d, want 1", got)
	}
}

// A rejected access token that cannot be renewed: the caller gets the Olist 401,
// and the log code tells a provider outage from a refused refresh token, which
// needs a new consent.
func TestRejectedTokenRefreshFailures(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01", "empresa_02")

	e.provider.revokeAccess("empresa_01")
	e.provider.setDown(true)
	rejected := func(company string) {
		t.Helper()
		assertERPError(t, g.get(company, "/pedidos"), http.StatusUnauthorized)
	}
	rejected("empresa_01")
	if state := e.status("empresa_01"); state != "active" {
		t.Errorf("status after a provider outage = %s", state)
	}
	e.provider.setDown(false)

	e.provider.revokeAccess("empresa_02")
	e.provider.revokeRefresh("empresa_02")
	rejected("empresa_02")
	if state := e.status("empresa_02"); state != "reauthorization_required" {
		t.Errorf("status after a refused refresh = %s", state)
	}
	g.assertMetrics(
		`gateway_requests_total{route="/pedidos",account="empresa_01",credential="partner",status="401",code="upstream_unavailable"} 1`,
		`gateway_requests_total{route="/pedidos",account="empresa_02",credential="partner",status="401",code="account_not_authorized"} 1`,
	)
}
