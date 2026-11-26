//go:build integration

package integration

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"
)

func (e *env) expire(company string) {
	e.t.Helper()
	_, err := e.pool.Exec(context.Background(), "UPDATE oauth_tokens SET access_expires_at=now()-interval '1 minute' WHERE account_id=$1", e.ids[company])
	if err != nil {
		e.t.Fatal(err)
	}
}

func TestConcurrentRefreshAndRestart(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	e.expire("empresa_01")
	var wg sync.WaitGroup
	results := make(chan response, 12)
	for range 12 {
		wg.Go(func() { results <- try(g.read("empresa_01", "/pedidos")) })
	}
	wg.Wait()
	close(results)
	for res := range results {
		e.assertData(res, "empresa_01", "/pedidos")
	}
	if got := e.provider.refreshCount(); got != 1 {
		t.Fatalf("refresh calls = %d, want 1", got)
	}
	g.assertMetrics(`gateway_token_refresh_total{account="empresa_01",result="refreshed"} 1`)
	g.stop()
	e.expire("empresa_01")
	restarted := e.start()
	e.assertData(restarted.get("empresa_01", "/pedidos"), "empresa_01", "/pedidos")
	if got := e.provider.refreshCount(); got != 2 {
		t.Errorf("refresh calls = %d, want 2", got)
	}
}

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

func TestRefreshFailure(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        int
		wantStatus    int
		code          string
		result        string
		accountStatus string
	}{
		{"invalid grant", http.StatusBadRequest, http.StatusConflict, "account_not_authorized", "reauthorization_required", "reauthorization_required"},
		{"server error", http.StatusInternalServerError, http.StatusBadGateway, "upstream_unavailable", "unavailable", "active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, map[string]string{"GATEWAY_REFRESH_BASE_DELAY": "1ms", "GATEWAY_REFRESH_MAX_DELAY": "2ms"})
			g := e.start()
			g.authorize("empresa_01")
			e.expire("empresa_01")
			e.provider.failRefresh(tc.status)
			res := g.get("empresa_01", "/pedidos")
			e.assertError(res, tc.wantStatus, tc.code)
			if got := e.status("empresa_01"); got != tc.accountStatus {
				t.Errorf("account status = %s", got)
			}
			g.assertMetrics(`gateway_token_refresh_total{account="empresa_01",result="` + tc.result + `"} 1`)
		})
	}
}

func TestSecondUnauthorizedResponse(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	e.olist.script("empresa_01", fault{status: 401}, fault{status: 401})
	res := g.get("empresa_01", "/pedidos")
	e.assertError(res, http.StatusBadGateway, "credential_rejected")
	if got := e.provider.refreshCount(); got != 1 {
		t.Errorf("refresh calls = %d, want 1", got)
	}
}

func TestRefreshWriteFailure(t *testing.T) {
	e := newEnv(t, nil)
	g := e.start()
	g.authorize("empresa_01")
	e.expire("empresa_01")
	_, err := e.pool.Exec(context.Background(), `CREATE FUNCTION fail_token_update() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test failure'; END $$; CREATE TRIGGER fail_token_update BEFORE UPDATE ON oauth_tokens FOR EACH ROW EXECUTE FUNCTION fail_token_update()`)
	if err != nil {
		t.Fatal(err)
	}
	res := g.get("empresa_01", "/pedidos")
	e.assertError(res, http.StatusConflict, "account_not_authorized")
	if got := e.status("empresa_01"); got != "reauthorization_required" {
		t.Errorf("account status = %s", got)
	}
	g.assertMetrics(`gateway_token_refresh_total{account="empresa_01",result="reauthorization_required"} 1`)
}

func TestIdleRefreshLoop(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_REFRESH_INTERVAL": "20ms"})
	g := e.start()
	g.authorize("empresa_01")
	_, err := e.pool.Exec(context.Background(), "UPDATE oauth_tokens SET refresh_expires_at=now()+interval '1 minute' WHERE account_id=$1", e.ids["empresa_01"])
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(wait)
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for e.provider.refreshCount() == 0 {
		select {
		case <-deadline:
			t.Fatal("refresh loop timed out")
		case <-ticker.C:
		}
	}
	e.assertData(g.get("empresa_01", "/pedidos"), "empresa_01", "/pedidos")
}

func TestRefreshTimeout(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_REFRESH_ATTEMPTS": "1", "GATEWAY_REQUEST_TIMEOUT": "25s"})
	g := e.start()
	g.authorize("empresa_01")
	e.expire("empresa_01")
	e.provider.hangRefresh()
	res := g.get("empresa_01", "/pedidos")
	e.assertError(res, http.StatusBadGateway, "upstream_unavailable")
	if got := e.status("empresa_01"); got != "active" {
		t.Errorf("account status = %s", got)
	}
}
