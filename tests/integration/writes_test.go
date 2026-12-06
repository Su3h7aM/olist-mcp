//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func (e *env) writer(accounts []string, grants ...storage.ModuleGrant) string {
	e.t.Helper()
	return e.credential("write fixture", accounts, mergeGrants(grants)...).Token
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
	const body = `{"observacoes":"fake-private-write-body","itens":[{"produto":{"id":1},"quantidade":2,"valorUnitario":10.5}]}`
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
		if items := queryValue[int](t, e.pool, `SELECT count(*) FROM replica.order_items i JOIN replica.orders p ON i.order_id=p.id
   WHERE p.account_id=$1 AND p.olist_id=$2 AND p.detail IS NOT NULL AND p.revision=p.write_revision`, e.ids[account], order.ID); items != 1 {
			t.Fatalf("%s: committed order items = %d", account, items)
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
	if n := queryValue[int](t, e.pool, `SELECT count(*) FROM write_log WHERE account_id=$1 AND operation_id='CriarPedidoAction'`, e.ids[account]); n != 1 {
		t.Fatalf("durable intent count when Olist received the request = %d", n)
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

// An XML cancellation names an invoice by number and series. The gateway reads it
// back only when the list proves exactly one such invoice.
func TestCancelledInvoiceReadBack(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	const path = "/notas/xml/cancelar"
	token := e.writer([]string{account}, writeGrant(http.MethodPost, path, account))
	g := e.start()
	g.authorize(account)
	e.olist.replyToWrite(http.MethodPost, path, writeReply{status: http.StatusOK, body: `{"numeroNota":"12","serieNota":"2"}`})
	e.olist.reply("/notas/5", `{"id":5}`)
	body, contentType := multipartForm(t, "xml", "<fictional/>", nil)
	page := func(total int, rows string) string {
		return fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, rows, total)
	}
	const match = `{"id":5,"numero":"12","serie":"2"}`
	for i, test := range []struct {
		name, page string
		detail     bool
	}{
		{"match by series", page(2, `{"id":4,"numero":"012","serie":"1"},`+match), true},
		{"skip malformed rows", page(3, `{"id":"bad","numero":"12","serie":"2"},{"id":0,"numero":"12","serie":"2"},`+match), true},
		{"ambiguous", page(2, `{"id":4,"numero":"12","serie":"2"},`+match), false},
		{"truncated", page(2, match), false},
		{"different number", page(1, `{"id":5,"numero":"13","serie":"2"}`), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			e.olist.reply("/notas", test.page)
			before := len(e.olist.callsOf(account))
			request := g.writeRequest(token, account, http.MethodPost, path, fmt.Sprintf("cancel-%d", i), body)
			request.header["Content-Type"] = contentType
			if res := g.send(request); res.status != http.StatusOK {
				t.Fatalf("cancel = %d %s", res.status, res.body)
			}
			calls := e.olist.callsOf(account)[before:]
			want := []string{"POST " + path + "?", "GET /notas?limit=100&numero=12&offset=0"}
			if test.detail {
				want = append(want, "GET /notas/5?")
			}
			if got := requestLines(calls); !slices.Equal(got, want) {
				t.Fatalf("upstream requests = %v, want %v", got, want)
			}
		})
	}
}

func requestLines(calls []call) []string {
	lines := make([]string, len(calls))
	for i, c := range calls {
		lines[i] = c.method + " " + c.path + "?" + c.query
	}
	return lines
}

// A cost write of a variation also reads back the product of the variation.
func TestVariantCostReadBack(t *testing.T) {
	e := newEnv(t, nil)
	account := companies[0]
	const single, batch = "/produtos/7/variacoes/8/custos/1", "/produtos/7/variacoes/custos"
	token := e.writer([]string{account}, writeGrant(http.MethodDelete, single, account), writeGrant(http.MethodPost, batch, account))
	g := e.start()
	g.authorize(account)
	e.olist.replyToWrite(http.MethodDelete, single, writeReply{status: http.StatusNoContent})
	e.olist.replyToWrite(http.MethodPost, batch, writeReply{status: http.StatusOK, body: `[{"idVariacao":8},{"idVariacao":9}]`})
	for _, id := range []int{7, 8, 9} {
		e.olist.reply(fmt.Sprintf("/produtos/%d", id), fmt.Sprintf(`{"id":%d}`, id))
		e.olist.reply(fmt.Sprintf("/produtos/%d/custos", id), `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`)
	}
	for _, test := range []struct {
		method, path, body string
		status             int
		reads              []string
	}{
		{http.MethodDelete, single, "", http.StatusNoContent, []string{"/produtos/7", "/produtos/8", "/produtos/8/custos"}},
		{http.MethodPost, batch, `{}`, http.StatusOK,
			[]string{"/produtos/7", "/produtos/8", "/produtos/8/custos", "/produtos/9", "/produtos/9/custos"}},
	} {
		before := len(e.olist.callsOf(account))
		if res := g.send(g.writeRequest(token, account, test.method, test.path, "variant-"+test.method, test.body)); res.status != test.status {
			t.Fatalf("%s %s = %d %s", test.method, test.path, res.status, res.body)
		}
		var reads []string
		for _, c := range e.olist.callsOf(account)[before+1:] {
			reads = append(reads, c.path)
		}
		if !slices.Equal(reads, test.reads) {
			t.Errorf("%s %s reads %v, want %v", test.method, test.path, reads, test.reads)
		}
	}
}
