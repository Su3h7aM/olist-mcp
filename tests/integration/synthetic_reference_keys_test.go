//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestSyntheticReferenceKeys(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	actor := admin.Actor{}
	partner, err := e.creds.Create(t.Context(), actor, "Reference test")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, partner.Token)
	orders := filteredGrant("", replica.ListOrders, nil)
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first, second}, []storage.ModuleGrant{orders}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	call := func(args string) typedReadResult { return readMCP(t, g, partner.Token, args) }
	const base = `{"entity":"orders","accounts":["empresa_01"],`
	list := call(base + `"fields":["id","customer_id"],"limit":10}`)
	if list.Error != nil || len(list.Rows) != 2 || (string(list.Rows[0].Data) != `{"id":42,"customer_id":7}` && string(list.Rows[0].Data) != `{"customer_id":7,"id":42}`) || !strings.Contains(string(list.Rows[1].Data), `"customer_id":null`) {
		t.Fatalf("list: %+v", list)
	}
	detail := call(base + `"id":42,"fields":["customer_id"],"include":[{"relation":"items","fields":["product_id"],"limit":2}]}`)
	if detail.Error != nil || len(detail.Rows) != 1 || !strings.Contains(string(detail.Rows[0].Data), `"product_id":3`) {
		t.Fatalf("detail and nested key: %+v", detail)
	}
	for _, input := range []string{
		base + `"fields":["id"],"include":[{"relation":"customer","fields":["id"]}]}`,
		base + `"fields":["id"],"where":[{"field":"customer.id","operator":"eq","values":[7]}]}`,
		base + `"count":true,"group_by":["customer.id"]}`,
	} {
		if got := call(input); got.Error == nil || got.Error.Code != "permission_denied" || got.Error.Message != "Select resources you can read in all selected accounts." {
			t.Fatalf("target relation was allowed: %+v", got)
		}
	}
	for _, op := range []string{"eq", "in"} {
		got := call(base + fmt.Sprintf(`"fields":["id"],"where":[{"field":"customer_id","operator":%q,"values":[7]}]}`, op))
		if got.Error != nil || len(got.Rows) != 1 || !strings.Contains(string(got.Rows[0].Data), `42`) {
			t.Fatalf("%s: %+v", op, got)
		}
	}
	groups := call(base + `"count":true,"group_by":["customer_id"]}`)
	if groups.Error != nil || len(groups.Rows) != 2 {
		t.Fatalf("groups: %+v", groups)
	}
	counts := make(map[string]int)
	for _, item := range groups.Rows {
		var result struct {
			Group   map[string]json.RawMessage `json:"group"`
			Metrics struct {
				Count int `json:"count"`
			} `json:"metrics"`
		}
		if err := json.Unmarshal(item.Data, &result); err != nil {
			t.Fatal(err)
		}
		counts[string(result.Group["customer_id"])] = result.Metrics.Count
	}
	if counts["7"] != 1 || counts["null"] != 1 {
		t.Fatalf("reference group counts: %v", counts)
	}
	for _, input := range []string{
		`{"entity":"orders","accounts":["empresa_01","empresa_02"],"fields":["customer_id"]}`,
		`{"entity":"orders","accounts":["empresa_01","empresa_02"],"count":true,"group_by":["customer_id"]}`,
		`{"entity":"orders","accounts":["empresa_01","empresa_02"],"fields":["id"],"where":[{"field":"customer_id","operator":"eq","values":[7]}]}`,
	} {
		got := call(input)
		if strings.Contains(input, `"count"`) || strings.Contains(input, `"where"`) {
			if got.Error == nil || strings.Contains(got.Error.Message, "tax_id") {
				t.Fatalf("multi-account group: %+v", got)
			}
		} else {
			if got.Error != nil || len(got.Rows) != 4 {
				t.Fatalf("multi-account projection: %+v", got)
			}
			seen := make(map[string]int)
			for _, row := range got.Rows {
				if string(row.Data) == `{"customer_id":7}` {
					seen[row.Account]++
				}
			}
			if seen[first] != 1 || seen[second] != 1 {
				t.Fatalf("account-local identities: %v", seen)
			}
		}
	}
	contacts := filteredGrant("", replica.ListContacts, map[string][]string{"codigo": {"not-visible"}})
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first, second}, []storage.ModuleGrant{orders, contacts}); err != nil {
		t.Fatal(err)
	}
	filtered := call(base + `"id":42,"fields":["customer_id"]}`)
	if filtered.Error != nil || len(filtered.Rows) != 1 || !strings.Contains(string(filtered.Rows[0].Data), `"customer_id":7`) {
		t.Fatalf("target fixed filter: %+v", filtered)
	}
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first, second}, []storage.ModuleGrant{orders, filteredGrant("", replica.ListContacts, nil)}); err != nil {
		t.Fatal(err)
	}
	included := call(base + `"id":42,"fields":["id"],"include":[{"relation":"customer","fields":["id"]}]}`)
	if included.Error != nil || len(included.Rows) != 1 || !strings.Contains(string(included.Rows[0].Data), `"customer":{"id":7}`) {
		t.Fatalf("granted include: %+v", included)
	}
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first, second}, []storage.ModuleGrant{orders}); err != nil {
		t.Fatal(err)
	}
	const withKey = base + `"fields":["id","customer_id"],"limit":1`
	const plain = base + `"fields":["id"],"limit":1`
	beforeTombstone := call(withKey + `}`)
	if beforeTombstone.Error != nil || beforeTombstone.Cursor == "" {
		t.Fatalf("pre-tombstone page: %+v", beforeTombstone)
	}
	// A target that is tombstoned or stale still supplies its identity.
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.contacts SET deleted_at=now(), detail_pending=true WHERE account_id=$1 AND olist_id=7`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	assertMCPInvalidCursor(t, call(fmt.Sprintf(`%s,"cursor":%q}`, withKey, beforeTombstone.Cursor)))
	tombstone := call(base + `"id":42,"fields":["customer_id"]}`)
	if tombstone.Error != nil || len(tombstone.Rows) != 1 || !strings.Contains(string(tombstone.Rows[0].Data), `"customer_id":7`) {
		t.Fatalf("tombstone: %+v", tombstone)
	}
	// A target payload change invalidates only pages that request the key.
	a, b := call(withKey+`}`), call(plain+`}`)
	if a.Error != nil || b.Error != nil || a.Cursor == "" || b.Cursor == "" {
		t.Fatalf("first pages: %+v %+v", a, b)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.contacts SET name='changed' WHERE account_id=$1 AND olist_id=7`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	assertMCPInvalidCursor(t, call(fmt.Sprintf(`%s,"cursor":%q}`, withKey, a.Cursor)))
	if next := call(fmt.Sprintf(`%s,"cursor":%q}`, plain, b.Cursor)); next.Error != nil || len(next.Rows) != 1 {
		t.Fatalf("unaffected page: %+v", next)
	}
	// Cursor invalidation also applies to grouped keys.
	grouped := call(base + `"count":true,"group_by":["customer_id"],"limit":1}`)
	if grouped.Error != nil || grouped.Cursor == "" {
		t.Fatalf("group page: %+v", grouped)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.contacts SET olist_id=8 WHERE account_id=$1 AND olist_id=7`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	assertMCPInvalidCursor(t, call(fmt.Sprintf(`%s"count":true,"group_by":["customer_id"],"limit":1,"cursor":%q}`, base, grouped.Cursor)))
	changed := call(base + `"id":42,"fields":["customer_id"]}`)
	var row map[string]any
	if changed.Error != nil || len(changed.Rows) != 1 || json.Unmarshal(changed.Rows[0].Data, &row) != nil || row["customer_id"] != float64(8) {
		t.Fatalf("changed identity: %+v", changed)
	}
	// The replica may temporarily contain an unresolved surrogate reference.
	if err := pgx.BeginFunc(t.Context(), e.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), `ALTER TABLE replica.orders DISABLE TRIGGER ALL`); err != nil {
			return err
		}
		if _, err := tx.Exec(t.Context(), `UPDATE replica.orders SET customer_id=900000001 WHERE account_id=$1 AND olist_id=42`, e.ids[first]); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), `ALTER TABLE replica.orders ENABLE TRIGGER ALL`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	missing := call(base + `"id":42,"fields":["customer_id"]}`)
	if missing.Error != nil || len(missing.Rows) != 1 || !strings.Contains(string(missing.Rows[0].Data), `"customer_id":null`) {
		t.Fatalf("missing local target: %+v", missing)
	}
	pending := call(withKey + `}`)
	if pending.Error != nil || pending.Cursor == "" {
		t.Fatalf("missing target page: %+v", pending)
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica.contacts (id,account_id,olist_id,raw,revision) OVERRIDING SYSTEM VALUE VALUES (900000001,$1,99,'{}',1)`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	assertMCPInvalidCursor(t, call(fmt.Sprintf(`%s,"cursor":%q}`, withKey, pending.Cursor)))
	resolved := call(base + `"id":42,"fields":["customer_id"]}`)
	if resolved.Error != nil || len(resolved.Rows) != 1 || !strings.Contains(string(resolved.Rows[0].Data), `"customer_id":99`) {
		t.Fatalf("resolved local target: %+v", resolved)
	}

}

func TestSyntheticReferenceKeysWindow(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	account := companies[0]
	seedMCP(t, e, account, 100, "North")
	ctx := t.Context()
	spec, _ := replica.ResourceByName(replica.Orders.Name)
	now := time.Now()
	window := replica.MonthWindow("created_at", now)
	day := window.Start.Format(time.DateOnly)
	run, err := replica.ReserveRevision(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	rev, err := replica.ReserveRevision(ctx, e.pool)
	if err != nil {
		t.Fatal(err)
	}
	page := replica.ListPage{Items: []json.RawMessage{fmt.Appendf(nil, `{"id":42,"numeroPedido":100,"situacao":3,"dataCriacao":%q,"cliente":{"id":7}}`, day)}}
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		if err := spec.EnsureWindow(ctx, tx, e.ids[account], window); err != nil {
			return err
		}
		if err := spec.StoreWindowPage(ctx, tx, e.ids[account], window, page, run, rev, 0); err != nil {
			return err
		}
		if err := spec.CompleteWindow(ctx, tx, e.ids[account], window, run, now, now); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE replica_coverage SET list_revision=NULL,list_observed_at=NULL WHERE account_id=$1 AND resource='orders'`, e.ids[account])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		revision, err := replica.ReserveOrderRevision(ctx, tx)
		if err != nil {
			return err
		}
		return replica.StoreOrderDetail(ctx, tx, e.ids[account], 42, revision, []byte(`{"id":42,"numeroPedido":100,"situacao":3,"cliente":{"id":7},"itens":[{"produto":{"id":3},"quantidade":2},{"produto":{"id":3},"quantidade":3}]}`))
	}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(account)
	request := fmt.Sprintf(`{"entity":"orders","accounts":["empresa_01"],"fields":["id"],"where":[{"field":"created_at","operator":"eq","values":[%q]},{"field":"customer_id","operator":"eq","values":[7]}]}`, day)
	result := readMCP(t, g, e.serviceToken, request)
	if result.Error != nil || len(result.Rows) != 1 || !strings.Contains(string(result.Rows[0].Data), `"id":42`) {
		t.Fatalf("window with reference: %+v", result)
	}
	ownedRequest := fmt.Sprintf(`{"entity":"order_items","accounts":["empresa_01"],"fields":["quantity"],"where":[{"field":"order.created_at","operator":"eq","values":[%q]},{"field":"product_id","operator":"eq","values":[3]}]}`, day)
	owned := readMCP(t, g, e.serviceToken, ownedRequest)
	if owned.Error != nil || len(owned.Rows) != 2 {
		t.Fatalf("owned window with reference: %+v", owned)
	}

}
