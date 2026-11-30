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
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestMCPOrderItemsRoot(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	ctx := t.Context()
	mustExec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	store := func(account string, id int64, body string) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
			revision, err := replica.ReserveOrderRevision(ctx, tx)
			if err != nil {
				return err
			}
			return replica.StoreOrderDetail(ctx, tx, e.ids[account], id, revision, []byte(body))
		}); err != nil {
			t.Fatal(err)
		}
	}
	store(first, 42, `{"id":42,"numeroPedido":100,"situacao":3,"data":"2026-10-03","cliente":{"id":7},"itens":[{"produto":{"id":3},"quantidade":2,"valorUnitario":1.234},{"produto":{"id":3},"quantidade":3,"valorUnitario":1.235},{"produto":{"id":5},"quantidade":12,"valorUnitario":2}]}`)
	store(first, 43, `{"id":43,"numeroPedido":101,"situacao":1,"data":"2026-10-04","itens":null}`)
	store(first, 44, `{"id":44,"numeroPedido":102,"situacao":3,"data":"2026-11-01"}`)
	store(first, 45, `{"id":45,"numeroPedido":103,"situacao":3,"data":"2026-10-15","itens":[{"quantidade":100}]}`)
	store(second, 42, `{"id":42,"numeroPedido":200,"situacao":3,"data":"2026-10-03","itens":[{"produto":{"id":3},"quantidade":8,"valorUnitario":3}]}`)
	store(second, 43, `{"id":43,"numeroPedido":201,"situacao":1,"data":"2026-10-04","itens":[]}`)
	mustExec(`UPDATE replica.products SET sku='000-SHARED',olist_id=CASE WHEN account_id=$1 THEN 13 ELSE olist_id END WHERE olist_id=3`, e.ids[second])
	mustExec(`UPDATE replica.products p SET sku='OTHER',name='Other product',detail='{}',detail_loaded=true,detail_pending=false,scan_revision=c.list_revision
	 FROM replica_coverage c WHERE p.account_id=c.account_id AND c.resource='products' AND p.olist_id=5`)
	mustExec(`INSERT INTO replica.sellers (account_id,olist_id,name,raw,list_item,revision,list_revision,scan_revision)
	 SELECT account_id,17,'North seller','{}','{"contato":{"cpfCnpj":"012.345.678-90"}}',list_revision,list_revision,list_revision
	 FROM replica_coverage WHERE account_id=$1 AND resource='orders'`, e.ids[first])
	mustExec(`INSERT INTO replica_coverage (account_id,resource,list_revision,list_observed_at)
	 SELECT account_id,'sellers',list_revision,list_observed_at FROM replica_coverage WHERE account_id=$1 AND resource='orders'`, e.ids[first])
	mustExec(`UPDATE replica.orders o SET seller_id=s.id FROM replica.sellers s WHERE o.account_id=s.account_id AND o.olist_id=42`)
	mustExec(`UPDATE replica.contacts SET tax_id_display='012.345.678-90' WHERE account_id=$1 AND olist_id=7`, e.ids[first])
	mustExec(`UPDATE replica_coverage SET list_observed_at=now()-interval '1 day' WHERE resource='orders'`)
	mustExec(`INSERT INTO replica_window_coverage (account_id,resource,date_field,window_start,window_end,list_key,generation,observed_at)
	 VALUES ($1,'orders','created_at','2026-10-01','2026-11-01','created_at',nextval('replica.observation_revision'),statement_timestamp())`, e.ids[first])
	mustExec(`INSERT INTO replica_window_members (account_id,resource,date_field,window_start,window_end,olist_id,list_date)
	 SELECT w.account_id,w.resource,w.date_field,w.window_start,w.window_end,o.olist_id,o.created_at FROM replica_window_coverage w
	 JOIN replica.orders o ON o.account_id=w.account_id WHERE o.olist_id IN (42,43) AND w.resource='orders'`)

	g := e.start()
	g.authorize(first, second)
	actor := admin.Actor{}
	partner, err := e.creds.Create(ctx, actor, "Order items test partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, partner.Token)
	orders := filteredGrant("", replica.ListOrders, map[string][]string{"situacao": {"3"}})
	if err := e.creds.SetPermissions(ctx, actor, partner.Credential.ID, []string{first}, []storage.ModuleGrant{orders}); err != nil {
		t.Fatal(err)
	}
	const october = `"where":[{"field":"order.created_at","operator":"gte","values":["2026-10-01"]},{"field":"order.created_at","operator":"lte","values":["2026-10-31"]}]`
	const bySKU = `{"entity":"order_items","accounts":["empresa_01","empresa_02"],"group_by":["product.sku"],"sum":["quantity","line_total"],"order_by":[{"metric":"sum","field":"quantity","direction":"desc"}],` + october
	const firstOnly = `{"entity":"order_items","accounts":["empresa_01"],`
	call := func(args string) typedReadResult { return readMCP(t, g, e.serviceToken, args) }
	checkError := func(page typedReadResult, code, path string) {
		t.Helper()
		if page.Error == nil || page.Error.Code != code || !strings.Contains(page.Error.Message, path) {
			t.Fatalf("want %s for %q, got %+v", code, path, page)
		}
	}

	description := sendMCP(t, g, partner.Token, "tools/call", "describe", `{"entity":"order_items"}`)
	if parseMCP(t, description).IsError || !strings.Contains(description.body, `"order.created_at"`) {
		t.Fatalf("item root discovery = %s", description.body)
	}
	checkError(call(firstOnly+`"id":42,"fields":["quantity"]}`), "invalid_arguments", "entity")
	checkError(readMCP(t, g, partner.Token, firstOnly+`"group_by":["product.sku"],"count":true}`), "permission_denied", "")
	checkError(readMCP(t, g, partner.Token, firstOnly+`"count":true,"where":[{"field":"order.status","operator":"eq","values":["approved"]}]}`), "fixed_filter_override", "filter")
	if page := readMCP(t, g, partner.Token, firstOnly+october+`,"count":true}`); page.Error != nil || len(page.Rows) != 1 || !strings.Contains(string(page.Rows[0].Data), `"count":3`) {
		t.Fatalf("fixed status must exclude an unobserved order: %+v", page)
	}

	narrow := firstOnly + `"count":true,"where":[{"field":"order.created_at","operator":"eq","values":["2026-10-03"]}]}`
	if page := call(narrow); page.Error != nil || len(page.Rows) != 1 || !strings.Contains(string(page.Rows[0].Data), `"count":3`) {
		t.Fatalf("date predicate must exclude an unobserved order in the same month: %+v", page)
	}

	kind := replicasync.DetailJobKind(replica.Orders)
	future := time.Now().Add(time.Hour)
	if _, err := jobs.NewQueue(e.pool).Enqueue(ctx, jobs.Request{Kind: kind, AccountID: e.ids[first], IdempotencyKey: kind, NextRun: future}); err != nil {
		t.Fatal(err)
	}
	checkError(call(firstOnly+october+`,"count":true}`), "data_not_ready", "relation items")
	var repeated bool
	if err := e.pool.QueryRow(ctx, `SELECT items_pending FROM replica.orders WHERE account_id=$1 AND olist_id=43`, e.ids[first]).Scan(&repeated); err != nil || repeated {
		t.Fatalf("current omission scheduled again = %t, error = %v", repeated, err)
	}
	mustExec(`UPDATE replica.orders SET detail_checked_at=now()-interval '7 days' WHERE account_id=$1 AND olist_id=43`, e.ids[first])
	checkError(call(firstOnly+october+`,"count":true}`), "data_not_ready", "relation items")
	var pending, woken bool
	if err := e.pool.QueryRow(ctx, `SELECT o.items_pending,j.next_run_at<$3 FROM replica.orders o JOIN jobs j
	 ON j.account_id=o.account_id AND j.kind=$2 AND j.idempotency_key=$2 WHERE o.account_id=$1 AND o.olist_id=43`, e.ids[first], kind, future).Scan(&pending, &woken); err != nil || !pending || !woken {
		t.Fatalf("missing item array queued = %t, job woke = %t, error = %v", pending, woken, err)
	}
	store(first, 43, `{"id":43,"numeroPedido":101,"situacao":1,"data":"2026-10-04","itens":[]}`)
	checkError(call(bySKU+`}`), "data_not_ready", "narrower date range")
	mustExec(`UPDATE replica_window_coverage SET generation=nextval('replica.observation_revision'),observed_at=statement_timestamp()
	 WHERE account_id=$1 AND resource='orders'`, e.ids[second])
	mustExec(`INSERT INTO replica_window_members (account_id,resource,date_field,window_start,window_end,olist_id,list_date)
	 SELECT w.account_id,w.resource,w.date_field,w.window_start,w.window_end,o.olist_id,o.created_at FROM replica_window_coverage w
	 JOIN replica.orders o ON o.account_id=w.account_id WHERE w.account_id=$1 AND o.olist_id IN (42,43) AND w.resource='orders'`, e.ids[second])

	ranked := call(bySKU + `,"total":true,"limit":5}`)
	if ranked.Error != nil || len(ranked.Rows) != 3 || ranked.Total == nil || *ranked.Total != 3 || ranked.HasMore {
		t.Fatalf("ranked order items = %+v", ranked)
	}
	for i, want := range []struct{ account, sku, quantity, amount string }{
		{first, "OTHER", "12", "24.00"}, {second, "000-SHARED", "8", "24.00"}, {first, "000-SHARED", "5", "6.17"},
	} {
		row := ranked.Rows[i]
		var result struct {
			Group   map[string]string
			Metrics struct {
				Sum struct {
					Quantity  string
					LineTotal struct{ Amount, Currency string } `json:"line_total"`
				}
			}
		}
		if err := json.Unmarshal(row.Data, &result); err != nil {
			t.Fatal(err)
		}
		sum := result.Metrics.Sum
		if row.Account != want.account || result.Group["product.sku"] != want.sku || sum.Quantity != want.quantity || sum.LineTotal.Amount != want.amount || sum.LineTotal.Currency != "BRL" {
			t.Fatalf("rank %d = %s %s, want %+v", i+1, row.Account, row.Data, want)
		}
	}

	firstRank := call(bySKU + `,"limit":1}`)
	if firstRank.Error != nil || firstRank.Cursor == "" {
		t.Fatalf("first rank page = %+v", firstRank)
	}
	continued := call(bySKU + fmt.Sprintf(`,"limit":1,"cursor":%q}`, firstRank.Cursor))
	if continued.Error != nil || len(continued.Rows) != 1 || continued.Rows[0].Account != second || !strings.Contains(string(continued.Rows[0].Data), `"product.sku":"000-SHARED"`) {
		t.Fatalf("second rank page = %+v", continued)
	}
	filtered := call(firstOnly + `"count":true,"where":[{"field":"order.created_at","operator":"eq","values":["2026-10-03"]},
	 {"field":"product.id","operator":"eq","values":[3]},{"field":"quantity","operator":"gte","values":["3"]}]}`)
	if filtered.Error != nil || len(filtered.Rows) != 1 || !strings.Contains(string(filtered.Rows[0].Data), `"count":1`) {
		t.Fatalf("product ID and quantity filter = %+v", filtered)
	}

	for _, next := range []struct{ sort, firstQty, secondQty string }{
		{"", "2", "3"}, {`,"order_by":[{"field":"order.created_at","direction":"desc"}]`, "2", "3"},
	} {
		request := firstOnly + october + `,"fields":["quantity","unit_price","line_total"],"limit":1,"total":true` + next.sort
		page := call(request + "}")
		if page.Error != nil || len(page.Rows) != 1 || page.Cursor == "" || page.Total == nil || *page.Total != 3 ||
			!strings.Contains(string(page.Rows[0].Data), `"quantity":"`+next.firstQty+`"`) || !strings.Contains(string(page.Rows[0].Data), `"currency":"BRL"`) {
			t.Fatalf("first item page = %+v", page)
		}
		page = call(request + fmt.Sprintf(`,"cursor":%q}`, page.Cursor))
		if page.Error != nil || len(page.Rows) != 1 || !strings.Contains(string(page.Rows[0].Data), `"quantity":"`+next.secondQty+`"`) {
			t.Fatalf("second item page = %+v", page)
		}
	}
	const dimensions = `,"group_by":["order.customer.tax_id","order.seller.cpf","product.id","order.status"],"count":true}`
	page := call(firstOnly + october + dimensions)
	if page.Error != nil || len(page.Rows) != 2 || !strings.Contains(string(page.Rows[0].Data), `"order.customer.tax_id":"01234567890"`) || !strings.Contains(string(page.Rows[0].Data), `"order.seller.cpf":"01234567890"`) || !strings.Contains(string(page.Rows[0].Data), `"product.id":{"id":3,`) {
		t.Fatalf("item dimension groups = %+v", page)
	}
	t.Run("cursor dependencies", func(t *testing.T) {
		request := strings.Replace(bySKU, `["product.sku"]`, `["product.sku","order.status","order.customer.tax_id"]`, 1) + `,"limit":1`
		for _, change := range []struct{ resource, sql string }{
			{"order_items", `UPDATE replica.order_items SET quantity=quantity+1 WHERE ordinal=0 AND order_id=(SELECT id FROM replica.orders WHERE account_id=$1 AND olist_id=42)`},
			{"orders", `UPDATE replica.orders SET status=4 WHERE account_id=$1 AND olist_id=42`},
			{"products", `UPDATE replica.products SET sku='OTHER-NEW' WHERE account_id=$1 AND olist_id=5`},
			{"contacts", `UPDATE replica.contacts SET tax_id_display=NULL WHERE account_id=$1 AND olist_id=7`},
		} {
			t.Run(change.resource, func(t *testing.T) {
				page := call(request + `}`)
				if page.Error != nil || page.Cursor == "" {
					t.Fatalf("first page = %+v", page)
				}
				resume := request + fmt.Sprintf(`,"cursor":%q}`, page.Cursor)
				if next := call(resume); next.Error != nil || len(next.Rows) != 1 {
					t.Fatalf("page before change = %+v", next)
				}
				mustExec(change.sql, e.ids[first])
				assertMCPInvalidCursor(t, call(resume))
			})
		}
	})
	mustExec(`UPDATE replica_coverage SET list_observed_at=statement_timestamp() WHERE resource='orders' AND account_id=$1`, e.ids[first])
	if mixed := call(bySKU + `,"limit":5}`); mixed.Error != nil || len(mixed.Rows) != 3 {
		t.Fatalf("mixed parent list and window proofs = %+v", mixed)
	}
}
