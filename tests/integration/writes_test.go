//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func (e *env) writer(accounts []string, grants ...storage.ModuleGrant) string {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	credential, err := e.creds.Create(ctx, admin.Actor{}, "write fixture")
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.creds.SetPermissions(ctx, admin.Actor{}, credential.Credential.ID, accounts, mergeGrants(grants)); err != nil {
		e.t.Fatal(err)
	}
	e.tokens = append(e.tokens, credential.Token)
	return credential.Token
}

// mergeGrants keeps one grant for each account and module, at the highest of
// their levels, because a credential holds one level of a module.
func mergeGrants(grants []storage.ModuleGrant) []storage.ModuleGrant {
	var merged []storage.ModuleGrant
	for _, grant := range grants {
		i := slices.IndexFunc(merged, func(held storage.ModuleGrant) bool {
			return held.AccountSlug == grant.AccountSlug && held.Module == grant.Module
		})
		if i < 0 {
			grant.FixedFilters = maps.Clone(grant.FixedFilters)
			merged = append(merged, grant)
			continue
		}
		if grant.Level.Includes(merged[i].Level) {
			merged[i].Level = grant.Level
		}
		if merged[i].FixedFilters == nil {
			merged[i].FixedFilters = maps.Clone(grant.FixedFilters)
		} else {
			maps.Copy(merged[i].FixedFilters, grant.FixedFilters)
		}
	}
	return merged
}

func writeGrant(method, path, account string) storage.ModuleGrant {
	op, ok := catalog.Find(method, path)
	if !ok {
		panic("missing fixture operation")
	}
	return storage.ModuleGrant{AccountSlug: account, Module: op.Scope().Module, Level: op.Scope().Capability}
}

func (i *instance) writeRequest(token, account, method, route, key, body string) request {
	r := i.readAs(token, account, route)
	r.method, r.body = method, body
	r.header["Idempotency-Key"] = key
	if body != "" {
		r.header["Content-Type"] = "application/json"
	}
	return r
}

func (o *fakeOlist) writesOf(account string) []call {
	return slices.DeleteFunc(o.callsOf(account), func(c call) bool { return c.method == http.MethodGet })
}

func TestMirrorWriteReplayAndAccountScope(t *testing.T) {
	e := newEnv(t, nil)
	a, b, denied := companies[0], companies[1], companies[2]
	token := e.writer([]string{a, b, denied}, writeGrant(http.MethodPost, "/pedidos", a), writeGrant(http.MethodPost, "/pedidos", b))
	g := e.start()
	g.authorize(a, b, denied)
	const key = "fixture-replay"
	const body = "{\"observacoes\":\"fake-private-write-body\"}"
	first := g.writeRequest(token, a, http.MethodPost, "/pedidos", key, body)
	invalid := first
	invalid.header = map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
	e.assertError(g.send(invalid), http.StatusBadRequest, "invalid_request")
	invalid.header["Idempotency-Key"] = key
	invalid.header["Content-Type"] = "text/plain"
	e.assertError(g.send(invalid), http.StatusUnsupportedMediaType, "unsupported_media_type")
	e.assertError(g.send(g.writeRequest(token, denied, http.MethodPost, "/pedidos", key, body)), http.StatusForbidden, "operation_not_allowed")
	e.assertError(g.send(g.writeRequest(token, a+","+b, http.MethodPost, "/pedidos", key, body)), http.StatusBadRequest, "invalid_request")
	if n := e.olist.callCount(); n != 0 {
		t.Fatalf("upstream calls for refused writes = %d", n)
	}
	res := g.send(first)
	order := decodeOrderCreation(t, res)
	again := g.send(first)
	if again.status != res.status || again.body != res.body || again.header.Get("Content-Type") != res.header.Get("Content-Type") {
		t.Fatalf("replay = %+v, want the original response %+v", again, res)
	}
	changed := first
	changed.body = `{"observacoes":"different request"}`
	e.assertError(g.send(changed), http.StatusConflict, "idempotency_conflict")
	other := decodeOrderCreation(t, g.send(g.writeRequest(token, b, http.MethodPost, "/pedidos", key, body)))
	if other.ID != order.ID || other.Number == order.Number {
		t.Fatalf("fixture account isolation: first %+v, other %+v", order, other)
	}
	for _, account := range []string{a, b} {
		calls := e.olist.writesOf(account)
		if len(calls) != 1 || calls[0].query != "" || calls[0].header.Get("Idempotency-Key") != "" {
			t.Fatalf("%s: got %d writes or request metadata escaped", account, len(calls))
		}
		all := e.olist.callsOf(account)
		if len(all) != 2 || all[1].method != http.MethodGet || all[1].path != fmt.Sprintf("/pedidos/%d", order.ID) {
			t.Fatalf("%s: expected one write and its read-back", account)
		}
		var items int
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM replica.order_items i JOIN replica.orders p ON i.order_id=p.id
   WHERE p.account_id=$1 AND p.olist_id=$2 AND p.detail IS NOT NULL AND p.revision=p.write_revision`, e.ids[account], order.ID).Scan(&items); err != nil || items != 1 {
			t.Fatalf("%s: committed order items = %d, %v", account, items, err)
		}
	}
	e.assertNoSecretsIn("the log", e.logs.String(), key, "fake-private-write-body")
}

type orderCreation struct {
	ID     int64
	Number string `json:"numeroPedido"`
}

func decodeOrderCreation(t *testing.T, res response) orderCreation {
	t.Helper()
	var result orderCreation
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &result) != nil || result.ID <= 0 || result.Number == "" {
		t.Fatalf("invalid order creation response: %d %s", res.status, res.body)
	}
	return result
}

func TestMirrorWriteUncertainAcrossRestart(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_UPSTREAM_TIMEOUT": "500ms"})
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/pedidos", account))
	g := e.start()
	g.authorize(account)
	e.olist.script(account, fault{hang: true})
	r := g.writeRequest(token, account, http.MethodPost, "/pedidos", "uncertain-fixture", `{"observacoes":"fictional"}`)
	done := make(chan response, 1)
	go func() { done <- try(r) }()
	arrived := await(t, e.olist.arrived)
	if arrived.method != http.MethodPost {
		t.Fatalf("upstream method = %s", arrived.method)
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM write_log WHERE account_id=$1 AND operation_id='CriarPedidoAction'`, e.ids[account]).Scan(&n); err != nil || n != 1 {
		t.Fatalf("durable intent count when Olist received the request = %d, %v", n, err)
	}
	// The second caller can see uncertainty even while the first call is pending.
	e.assertError(g.send(r), http.StatusConflict, "write_uncertain")
	e.assertError(await(t, done), http.StatusConflict, "write_uncertain")
	await(t, e.olist.ended)
	g.stop()
	g = e.start()
	r.url = g.api + "/v1/pedidos?contas=" + account
	e.assertError(g.send(r), http.StatusConflict, "write_uncertain")
	if n := len(e.olist.writesOf(account)); n != 1 {
		t.Fatalf("Olist writes = %d, want one after retry and restart", n)
	}
}

func TestMirrorQuoteCreateAndDelete(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/orcamentos", account), writeGrant(http.MethodDelete, "/orcamentos/1", account))
	g := e.start()
	g.authorize(account)
	for _, path := range []string{"/pedidos", "/orcamentos"} {
		request := g.readAs(token, account, path)
		request.method = http.MethodOptions
		result := g.send(request)
		e.assertError(result, http.StatusMethodNotAllowed, "method_not_allowed")
		if got := result.header.Get("Allow"); got != "GET, POST" {
			t.Errorf("%s: Allow = %q, want GET, POST", path, got)
		}
	}
	res := g.send(g.writeRequest(token, account, http.MethodPost, "/orcamentos", "quote-fixture", `{"observacao":"fictional"}`))
	var quote struct {
		ID     int64
		Number string `json:"numeroProposta"`
	}
	if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &quote) != nil || quote.ID <= 0 || quote.Number == "" {
		t.Fatalf("invalid quote creation: %d %s", res.status, res.body)
	}
	deletion := g.writeRequest(token, account, http.MethodDelete, fmt.Sprintf("/orcamentos/%d", quote.ID), "quote-delete", "")
	for range 2 {
		res = g.send(deletion)
		if res.status != http.StatusNoContent || res.body != "" {
			t.Fatalf("quote deletion = %d %q, want empty 204", res.status, res.body)
		}
	}
	// The quote is a replica resource, so a confirmed write refreshes it: one
	// read-back after the create and one after the delete.
	calls := e.olist.callsOf(account)
	want := []struct{ method, path string }{
		{http.MethodPost, "/orcamentos"},
		{http.MethodGet, fmt.Sprintf("/orcamentos/%d", quote.ID)},
		{http.MethodDelete, fmt.Sprintf("/orcamentos/%d", quote.ID)},
		{http.MethodGet, fmt.Sprintf("/orcamentos/%d", quote.ID)},
	}
	if len(calls) != len(want) {
		t.Fatalf("upstream calls = %d, want create, its read-back, the delete and its read-back", len(calls))
	}
	for i, expected := range want {
		if calls[i].method != expected.method || calls[i].path != expected.path {
			t.Errorf("call %d = %s %s, want %s %s", i, calls[i].method, calls[i].path, expected.method, expected.path)
		}
	}
}

func TestMirrorWriteReadBackFailureKeepsSuccess(t *testing.T) {
	e := newEnv(t, nil)
	e.olist.contractOrders = true
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPut, "/pedidos/1/situacao", account))
	g := e.start()
	g.authorize(account)
	const detail = "/pedidos/1"
	if res := g.get(account, detail); res.status != http.StatusOK {
		t.Fatalf("initial order detail: %d %s", res.status, res.body)
	}
	for _, tc := range []struct{ status, situacao int }{{http.StatusNotFound, 4}, {http.StatusOK, 7}} {
		earlier, err := replica.ReserveOrderRevision(t.Context(), e.pool)
		if err != nil {
			t.Fatal(err)
		}
		// 404 simulates a read-back failure. 200 with an error payload simulates a
		// response that the replica cannot store. Both leave a previously cached order.
		e.olist.script(account, fault{}, fault{status: tc.status})
		write := g.writeRequest(token, account, http.MethodPut, detail+"/situacao", fmt.Sprintf("read-back-%d", tc.status), fmt.Sprintf(`{"situacao":%d}`, tc.situacao))
		before := e.olist.callCount()
		for range 2 {
			if res := g.send(write); res.status != http.StatusNoContent || res.body != "" {
				t.Fatalf("write response: %d %s", res.status, res.body)
			}
		}
		if n := e.olist.callCount() - before; n != 2 {
			t.Fatalf("upstream calls before next read = %d, want one write and one read-back", n)
		}
		if err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
			const old = `{"id":1,"numeroPedido":11,"situacao":3}`
			return replica.StoreOrderDetail(t.Context(), tx, e.ids[account], 1, earlier, []byte(old))
		}); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			res := g.get(account, detail)
			var order struct{ Situacao int }
			if res.status != http.StatusOK || json.Unmarshal([]byte(res.body), &order) != nil || order.Situacao != tc.situacao {
				t.Fatalf("order after write: %d %s", res.status, res.body)
			}
		}
		if n := e.olist.callCount() - before; n != 3 {
			t.Fatalf("upstream calls = %d, want only the first subsequent GET to read through", n)
		}
	}
}

func TestMirrorWriteLooksUpKnownUncertainTarget(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_UPSTREAM_TIMEOUT": "500ms"})
	e.olist.contractOrders = true
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPut, "/pedidos/1/situacao", account))
	g := e.start()
	g.authorize(account)
	e.olist.script(account, fault{hang: true})
	r := g.writeRequest(token, account, http.MethodPut, "/pedidos/1/situacao", "uncertain-update", `{"situacao":4}`)
	for range 2 {
		e.assertError(g.send(r), http.StatusConflict, "write_uncertain")
	}
	calls := e.olist.callsOf(account)
	if len(calls) != 2 || calls[0].method != http.MethodPut || calls[1].method != http.MethodGet || calls[1].path != "/pedidos/1" {
		t.Fatal("expected one Olist write and one lookup of its known target")
	}
	var status int
	if err := e.pool.QueryRow(context.Background(), `SELECT lookup_status FROM write_log WHERE account_id=$1 AND finished_at IS NOT NULL`, e.ids[account]).Scan(&status); err != nil || status != http.StatusOK {
		t.Fatalf("lookup status = %d, %v", status, err)
	}
}

func TestMirrorWriteQuotaDoesNotBlockReadsOrReplay(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_REQUEST_TIMEOUT": "2s"})
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/orcamentos", account))
	g := e.start()
	g.authorize(account)
	e.olist.script(account, fault{headers: map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": "60"}})
	first := g.writeRequest(token, account, http.MethodPost, "/orcamentos", "write-quota-first", `{"observacao":"fictional"}`)
	if res := g.send(first); res.status != http.StatusOK {
		t.Fatalf("first write: %d %s", res.status, res.body)
	}
	second := g.writeRequest(token, account, http.MethodPost, "/orcamentos", "write-quota-second", first.body)
	for range 2 {
		e.assertError(g.send(second), http.StatusTooManyRequests, "rate_limited")
	}
	if res := g.send(first); res.status != http.StatusOK {
		t.Fatalf("replay: %d %s", res.status, res.body)
	}
	e.assertData(g.get(account, "/produtos/1"), account, "/produtos/1")
	if n := len(e.olist.writesOf(account)); n != 1 {
		t.Fatalf("upstream writes = %d, want one", n)
	}
}

func TestMirrorDuplicateWritesDoNotWaitForBudget(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_BUDGET_MAX_CONCURRENT": "2"})
	account := companies[0]
	token := e.writer([]string{account}, writeGrant(http.MethodPost, "/orcamentos", account))
	g := e.start()
	g.authorize(account)
	release := make(chan struct{})
	defer func() {
		if release != nil {
			close(release)
		}
	}()
	e.olist.script(account, fault{hang: true, release: release}, fault{hang: true, release: release})
	blockers := make(chan response, 2)
	for index := range cap(blockers) {
		block := g.writeRequest(token, account, http.MethodPost, "/orcamentos", fmt.Sprintf("hold-slot-%d", index), `{}`)
		go func() { blockers <- try(block) }()
		await(t, e.olist.arrived)
	}
	duplicates := make(chan response, 8)
	for index := range cap(duplicates) {
		request := g.writeRequest(token, account, http.MethodPost, "/orcamentos", "one-winner", fmt.Sprintf(`{"observacao":"fixture %d"}`, index))
		go func() { duplicates <- try(request) }()
	}
	deadline := time.After(2 * time.Second)
	for range cap(duplicates) - 1 {
		select {
		case got := <-duplicates:
			e.assertError(got, http.StatusConflict, "idempotency_conflict")
		case <-deadline:
			t.Fatal("duplicate writes waited for an upstream slot")
		}
	}
	close(release)
	release = nil
	for range cap(blockers) {
		if got := await(t, blockers); got.status != http.StatusOK {
			t.Fatalf("slot holder = %d, %v", got.status, got.err)
		}
	}
	if got := await(t, duplicates); got.status != http.StatusOK {
		t.Fatalf("winning write = %d, %v", got.status, got.err)
	}
	if got := len(e.olist.writesOf(account)); got != 3 {
		t.Fatalf("Olist writes = %d, want two slot holders and one winner", got)
	}
}
