//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestPartnerCredentialPermissionsAndFixedFilters(t *testing.T) {
	e := newEnv(t, nil)
	ctx := context.Background()

	partner, err := e.creds.Create(ctx, admin.Actor{}, "partner-collection")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, partner.Token)
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, partner.Credential.ID,
		[]string{"empresa_01", "empresa_02"},
		[]storage.ModuleGrant{{
			Scope: catalog.ParseScope("receivables:read"), FixedFilters: map[string]map[string][]string{"ListarContasReceberAction": {"situacao": {"atrasadas"}}}}},
	); err != nil {
		t.Fatal(err)
	}

	g := e.start()
	g.authorize("empresa_01", "empresa_02", "empresa_03")

	// Partner reads overdue receivables on both granted accounts; fixed filter is applied.
	for _, company := range []string{"empresa_01", "empresa_02"} {
		res := g.getAs(partner.Token, company, "/contas-receber?limit=10")
		e.assertData(res, company, "/contas-receber")
		calls := e.olist.callsOf(company)
		if len(calls) != 1 {
			t.Fatalf("%s: calls = %d, want 1", company, len(calls))
		}
		q, err := url.ParseQuery(calls[0].query)
		if err != nil {
			t.Fatal(err)
		}
		if q.Get("situacao") != "atrasadas" || q.Get("limit") != "10" {
			t.Errorf("%s: upstream query = %q, want situacao=atrasadas&limit=10", company, calls[0].query)
		}
	}

	beforeDenied := e.olist.callCount()

	// Denied account looks identical to unknown account.
	denied := g.getAs(partner.Token, "empresa_03", "/contas-receber")
	unknown := g.getAs(partner.Token, "empresa_99", "/contas-receber")
	if denied.status != unknown.status || denied.body != unknown.body {
		t.Errorf("denied (%d %s) != unknown (%d %s)", denied.status, denied.body, unknown.status, unknown.body)
	}
	e.assertError(denied, http.StatusNotFound, "account_not_found")

	// Denied operation returns 403.
	e.assertError(g.getAs(partner.Token, "empresa_01", "/pedidos"), http.StatusForbidden, "operation_not_allowed")

	// Overriding or sending a fixed filter parameter returns 403.
	for _, q := range []string{"?situacao=pago", "?situacao=atrasadas"} {
		e.assertError(g.getAs(partner.Token, "empresa_01", "/contas-receber"+q), http.StatusForbidden, "filter_not_allowed")
	}

	// Wrong-case or aliased query parameters not in the catalog return 400 and are never forwarded.
	for _, q := range []string{"?Situacao=aberto", "?situacao[]=aberto"} {
		e.assertError(g.getAs(partner.Token, "empresa_01", "/contas-receber"+q), http.StatusBadRequest, "invalid_request")
	}

	// A read-only credential cannot use the write route.
	postReq := g.readAs(partner.Token, "empresa_01", "/contas-receber")
	postReq.method = http.MethodPost
	e.assertError(g.send(postReq), http.StatusForbidden, "operation_not_allowed")

	// Revoking the credential immediately causes 401.
	if err := e.creds.Revoke(ctx, admin.Actor{}, partner.Credential.ID); err != nil {
		t.Fatal(err)
	}
	e.assertError(g.getAs(partner.Token, "empresa_01", "/contas-receber"), http.StatusUnauthorized, "unauthorized")

	if got := e.olist.callCount(); got != beforeDenied {
		t.Errorf("denied/revoked requests reached Olist: %d extra calls", got-beforeDenied)
	}
}

func TestPerCredentialRateLimit(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_REQUEST_TIMEOUT": "200ms"})
	ctx := context.Background()

	slow, err := e.creds.Create(ctx, admin.Actor{}, "partner-slow")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, slow.Token)
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, slow.Credential.ID, []string{"empresa_01"}, []storage.ModuleGrant{
		{Scope: catalog.ParseScope("orders:read")},
	}); err != nil {
		t.Fatal(err)
	}
	rpm := 1
	if err := e.creds.SetRate(ctx, admin.Actor{}, slow.Credential.ID, &rpm); err != nil {
		t.Fatal(err)
	}

	g := e.start()
	g.authorize("empresa_01")

	e.assertData(g.getAs(slow.Token, "empresa_01", "/pedidos"), "empresa_01", "/pedidos")
	limited := g.getAs(slow.Token, "empresa_01", "/pedidos")
	e.assertError(limited, http.StatusTooManyRequests, "rate_limited")
	if limited.header.Get("Retry-After") == "" {
		t.Error("missing Retry-After header")
	}

	// Other credentials on the same account are not blocked.
	e.assertData(g.get("empresa_01", "/pedidos"), "empresa_01", "/pedidos")
}

func TestAccessLogWrittenPurgedAndSecretFree(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_ACCESS_LOG_RETENTION": "1h"})
	ctx := context.Background()

	partner, err := e.creds.Create(ctx, admin.Actor{}, "partner-log")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, partner.Token)
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, partner.Credential.ID,
		[]string{"empresa_01"},
		[]storage.ModuleGrant{{
			Scope: catalog.ParseScope("receivables:read"), FixedFilters: map[string]map[string][]string{"ListarContasReceberAction": {"situacao": {"atrasadas"}}}}},
	); err != nil {
		t.Fatal(err)
	}

	g := e.start()
	g.authorize("empresa_01")

	// 1. Successful request with Cloudflare and forwarding headers.
	req := g.readAs(partner.Token, "empresa_01", "/contas-receber?limit=5")
	req.header["CF-Connecting-IP"] = "203.0.113.55"
	req.header["CF-Ray"] = "fake-ray-id"
	req.header["Forwarded"] = "for=203.0.113.55;proto=https"
	req.header["X-Forwarded-For"] = "203.0.113.55"
	okRes := g.send(req)
	e.assertData(okRes, "empresa_01", "/contas-receber")

	// 2. Denied filter request.
	deniedReq := g.readAs(partner.Token, "empresa_01", "/contas-receber?situacao=pago")
	deniedReq.header["CF-Connecting-IP"] = "203.0.113.55"
	deniedRes := g.send(deniedReq)
	e.assertError(deniedRes, http.StatusForbidden, "filter_not_allowed")

	// 3. Revoke and send failed-auth request.
	if err := e.creds.Revoke(ctx, admin.Actor{}, partner.Credential.ID); err != nil {
		t.Fatal(err)
	}
	revokedReq := g.readAs(partner.Token, "empresa_01", "/contas-receber")
	revokedReq.header["CF-Connecting-IP"] = "198.51.100.7"
	revokedRes := g.send(revokedReq)
	e.assertError(revokedRes, http.StatusUnauthorized, "unauthorized")

	// Stop flushes all buffered access log rows to PostgreSQL.
	g.stop()

	rows, err := e.store.ListAccessLogs(ctx, storage.AccessLogFilter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("access_log rows = %d, want 3", len(rows))
	}

	byReqID := make(map[string]storage.AccessLogEntry, len(rows))
	for _, row := range rows {
		byReqID[row.RequestID] = row
		encoded, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		text := string(encoded)
		// Never store any credential token, Olist token, or response body.
		for _, secret := range append(e.provider.knownSecrets(), partner.Token, e.serviceToken, metricsToken, privateData) {
			if strings.Contains(text, secret) {
				t.Errorf("access_log row %s holds secret %q", row.RequestID, secret)
			}
		}
	}

	okRow := byReqID[okRes.header.Get("X-Request-Id")]
	if okRow.CredentialID == nil || *okRow.CredentialID != partner.Credential.ID ||
		okRow.CredentialName != "partner-log" || okRow.TokenPrefix != partner.Credential.TokenPrefix ||
		okRow.ClientIP != "203.0.113.55" || okRow.AccountSlug != "empresa_01" ||
		okRow.OperationID != "ListarContasReceberAction" || okRow.Method != "GET" ||
		okRow.Path != "/v1/contas-receber" || okRow.QueryString != "limit=5" ||
		!reflect.DeepEqual(okRow.FixedFilters, map[string][]string{"situacao": {"atrasadas"}}) ||
		okRow.Status != 200 || okRow.ErrorCode != "" || okRow.Attempts != 1 || okRow.ResponseBytes == 0 {
		t.Errorf("unexpected okRow: %+v", okRow)
	}

	deniedRow := byReqID[deniedRes.header.Get("X-Request-Id")]
	if deniedRow.Status != 403 || deniedRow.ErrorCode != "filter_not_allowed" || deniedRow.Attempts != 0 {
		t.Errorf("unexpected deniedRow: %+v", deniedRow)
	}

	revokedRow := byReqID[revokedRes.header.Get("X-Request-Id")]
	if revokedRow.CredentialID != nil || revokedRow.TokenPrefix != partner.Credential.TokenPrefix ||
		revokedRow.ClientIP != "198.51.100.7" || revokedRow.Status != 401 || revokedRow.ErrorCode != "unauthorized" {
		t.Errorf("unexpected revokedRow: %+v", revokedRow)
	}

	// Backdate the okRow past retention (1h) and restart gateway so startup purge deletes it.
	if _, err := e.pool.Exec(ctx, "UPDATE access_log SET occurred_at = $1 WHERE request_id = $2",
		time.Now().UTC().Add(-2*time.Hour), okRow.RequestID); err != nil {
		t.Fatal(err)
	}
	g2 := e.start()
	deadline := time.Now().Add(wait)
	var remaining []storage.AccessLogEntry
	for {
		remaining, err = e.store.ListAccessLogs(ctx, storage.AccessLogFilter{Limit: 20})
		if err != nil {
			t.Fatal(err)
		}
		if len(remaining) == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	g2.stop()

	if len(remaining) != 2 {
		t.Fatalf("after purge access_log rows = %d, want 2", len(remaining))
	}
	for _, row := range remaining {
		if row.RequestID == okRow.RequestID {
			t.Errorf("expired row %s was not purged", okRow.RequestID)
		}
	}
}
