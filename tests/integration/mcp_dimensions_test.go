//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestMCPRelationDimensions(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	for _, sql := range []string{
		`UPDATE replica.contacts SET tax_id_display=CASE WHEN account_id=$1 THEN '012.345.678-90' ELSE '12.345.678/0000-04' END, code='visible'`,
		`INSERT INTO replica.contacts (account_id,olist_id,raw,detail,detail_loaded,detail_pending,revision,scan_revision,tax_id_display,code)
		 SELECT account_id,x.id,'{}','{}',true,false,revision,scan_revision,x.tax_id,'hidden' FROM replica.contacts
		 CROSS JOIN (VALUES(8,'012.345.678-90'),(9,NULL)) x(id,tax_id) WHERE olist_id=7`,
		`INSERT INTO replica.orders (account_id,olist_id,raw,revision,scan_revision,customer_id)
		 SELECT o.account_id, c.olist_id+36,'{}',o.revision,o.scan_revision,c.id FROM replica.orders o
		 JOIN replica.contacts c ON c.account_id=o.account_id AND (c.olist_id=8 OR c.olist_id=9 AND c.account_id=$1) WHERE o.olist_id=42`,
		`INSERT INTO replica.sellers (account_id,olist_id,name,raw,list_item,revision,list_revision,scan_revision)
		 SELECT account_id,17,CASE WHEN account_id=$1 THEN 'North' ELSE 'South' END,'{}',
		 '{"contato":{"cpfCnpj":"012.345.678-90"}}',list_revision,list_revision,list_revision FROM replica_coverage WHERE resource='orders'`,
		`INSERT INTO replica_coverage (account_id,resource,list_revision,list_observed_at)
		 SELECT account_id,'sellers',list_revision,list_observed_at FROM replica_coverage WHERE resource='orders'`,
		`UPDATE replica.orders o SET seller_id=s.id FROM replica.sellers s WHERE o.account_id=s.account_id AND o.olist_id IN (42,44)`,
		`UPDATE replica.contacts c SET seller_id=s.id FROM replica.sellers s WHERE c.account_id=s.account_id AND c.olist_id IN (7,8)`,
	} {
		var args []any
		if strings.Contains(sql, "$1") {
			args = append(args, e.ids[first])
		}
		if _, err := e.pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	g := e.start()
	g.authorize(first, second)
	call := func(args string) typedReadResult { return readMCP(t, g, e.serviceToken, args) }
	description := describeMCPArguments(t, g, e.serviceToken, `{"entity":"orders"}`)
	if seller := description.Dimensions["seller.id"]; seller.BusinessKey != "cpf" || seller.Label != "name" {
		t.Fatalf("seller dimension = %+v", seller)
	}
	itemDescription := describeMCPArguments(t, g, e.serviceToken, `{"entity":"orders","relation":["items"]}`)
	if sku := itemDescription.Dimensions["product.sku"]; sku.Type != "string" {
		t.Fatalf("product SKU dimension = %+v", sku)
	}
	const accounts = `,"accounts":["empresa_01","empresa_02"]`
	const fields = `{"entity":"orders","fields":["order_number"]` + accounts
	const aggregate = `{"entity":"orders","count":true`
	const contactGroups = aggregate + accounts + `,"group_by":["customer.tax_id"]`
	groupCounts := func(page typedReadResult, key string, want map[string]int) {
		t.Helper()
		if page.Error != nil || page.HasMore {
			t.Fatalf("groups = %+v", page)
		}
		got := make(map[string]int)
		for _, row := range page.Rows {
			var data struct {
				Group   map[string]json.RawMessage
				Metrics struct{ Count int }
			}
			if err := json.Unmarshal(row.Data, &data); err != nil {
				t.Fatal(err)
			}
			got[row.Account+":"+string(data.Group[key])] = data.Metrics.Count
		}
		if len(page.Rows) != len(want) || !maps.Equal(got, want) {
			t.Fatalf("groups = %v, want %v", got, want)
		}
	}
	groupCounts(call(contactGroups+`}`), "customer.tax_id", map[string]int{
		first + `:"01234567890"`: 2, first + ":null": 2,
		second + `:"01234567890"`: 1, second + `:"12345678000004"`: 1, second + ":null": 1,
	})
	const byContact = `,"where":[{"field":"customer.tax_id","operator":"eq","values":["01234567890"]}]`
	groupCounts(call(contactGroups+byContact+`}`), "customer.tax_id", map[string]int{first + `:"01234567890"`: 2, second + `:"01234567890"`: 1})
	if page := call(fields + byContact + `,"total":true,"limit":2}`); page.Error != nil || len(page.Rows) != 2 || page.Total == nil || *page.Total != 3 || page.Cursor == "" {
		t.Fatalf("filtered records = %+v", page)
	}
	if page := call(aggregate + accounts + byContact + `}`); page.Error != nil || len(page.Rows) != 2 {
		t.Fatalf("account counts = %+v", page)
	}
	groupCounts(call(aggregate+accounts+`,"group_by":["seller.tax_id"]}`), "seller.tax_id", map[string]int{
		first + `:"01234567890"`: 2, first + ":null": 2, second + `:"01234567890"`: 2, second + ":null": 1,
	})
	groupCounts(call(aggregate+accounts+`,"group_by":["customer.seller.cpf"]}`), "customer.seller.cpf", map[string]int{
		first + `:"01234567890"`: 2, first + ":null": 2, second + `:"01234567890"`: 2, second + ":null": 1,
	})
	const bySeller = aggregate + `,"accounts":["empresa_01"],"group_by":["seller.id"]`
	groupCounts(call(bySeller+`}`), "seller.id", map[string]int{first + `:{"id":17,"label":"North"}`: 2, first + ":null": 2})
	page := call(bySeller + `,"limit":1}`)
	if page.Error != nil || page.Cursor == "" {
		t.Fatalf("first seller group = %+v", page)
	}
	resume := fmt.Sprintf(`%s,"limit":1,"cursor":%q}`, bySeller, page.Cursor)
	groupCounts(call(resume), "seller.id", map[string]int{first + ":null": 2})
	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.sellers SET name='New name' WHERE account_id=$1`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	assertMCPInvalidCursor(t, call(resume))
	groupCounts(call(bySeller+`}`), "seller.id", map[string]int{first + `:{"id":17,"label":"New name"}`: 2, first + ":null": 2})

	for _, tc := range []struct{ request, businessKey string }{
		{aggregate + accounts + `,"group_by":["seller.id"]}`, "seller.cpf"},
		{fields + `,"where":[{"field":"customer.id","operator":"eq","values":[7]}]}`, "customer.tax_id"},
		{`{"entity":"products","count":true,"group_by":["id"]` + accounts + `}`, "sku"},
	} {
		if page := call(tc.request); page.Error == nil || page.Error.Code != "invalid_arguments" || !strings.Contains(page.Error.Message, tc.businessKey) {
			t.Fatalf("multi-account ID = %+v", page)
		}
	}
	actor := admin.Actor{}
	partner, err := e.creds.Create(t.Context(), actor, "Dimension test partner")
	if err != nil {
		t.Fatal(err)
	}
	e.tokens = append(e.tokens, partner.Token)
	orders := filteredGrant("", replica.ListOrders, nil)
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first, second}, []storage.ModuleGrant{orders}); err != nil {
		t.Fatal(err)
	}
	if refused := readMCP(t, g, partner.Token, contactGroups+`}`); refused.Error == nil || refused.Error.Code != "permission_denied" {
		t.Fatalf("target grant = %+v", refused)
	}
	contacts := filteredGrant("", replica.ListContacts, map[string][]string{"codigo": {"visible"}})
	if err := e.creds.SetPermissions(t.Context(), actor, partner.Credential.ID, []string{first, second}, []storage.ModuleGrant{orders, contacts}); err != nil {
		t.Fatal(err)
	}
	groupCounts(readMCP(t, g, partner.Token, contactGroups+`}`), "customer.tax_id", map[string]int{
		first + `:"01234567890"`: 1, first + ":null": 3, second + `:"12345678000004"`: 1, second + ":null": 2,
	})
	groupCounts(readMCP(t, g, partner.Token, contactGroups+byContact+`}`), "customer.tax_id", map[string]int{first + `:"01234567890"`: 1})

	if _, err := e.pool.Exec(t.Context(), `UPDATE replica.contacts SET detail_pending=true WHERE account_id=$1 AND olist_id=9`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	groupCounts(readMCP(t, g, partner.Token, contactGroups+byContact+`}`), "customer.tax_id", map[string]int{first + `:"01234567890"`: 1})
	if pending := call(contactGroups + byContact + `}`); pending.Error == nil || pending.Error.Code != "data_not_ready" || !strings.Contains(pending.Error.Message, "customer.tax_id") {
		t.Fatalf("pending reference = %+v", pending)
	}
}

func TestMCPProductDimensions(t *testing.T) {
	e := newEnv(t, map[string]string{"GATEWAY_MCP_ORIGIN": mcpTestOrigin})
	first, second := companies[0], companies[1]
	seedMCP(t, e, first, 100, "North")
	seedMCP(t, e, second, 200, "South")
	ctx := t.Context()
	for i, account := range []string{first, second} {
		revision, err := replica.ReserveOrderRevision(ctx, e.pool)
		if err != nil {
			t.Fatal(err)
		}
		body := fmt.Appendf(nil, `{"id":43,"numeroPedido":%d,"situacao":1,"itens":[]}`, 101+i*100)
		if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
			return replica.StoreOrderDetail(ctx, tx, e.ids[account], 43, revision, body)
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, `UPDATE replica.products SET sku='000-A' WHERE olist_id=3`); err != nil {
		t.Fatal(err)
	}
	spec, _ := replica.ResourceByName(replica.ProductCategories.Name)
	page, err := spec.DecodePage([]byte(`[{"id":1,"descricao":"Hardware","filhas":[{"id":2,"descricao":"Bolts","filhas":[]}]}]`), 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, e.pool, func(tx pgx.Tx) error {
		account := e.ids[first]
		rev, err := replica.ReserveRevision(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := spec.StartSweep(ctx, tx, account, rev, false); err != nil {
			return err
		}
		if err := spec.StorePage(ctx, tx, account, page, rev, rev, false); err != nil {
			return err
		}
		if err := spec.CompleteSweep(ctx, tx, account, rev, 2, false); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE replica_coverage SET list_observed_at=now() WHERE account_id=$1 AND resource='product_categories'`, account)
		if err != nil {
			return err
		}
		newRev, err := replica.ReserveRevision(ctx, tx)
		if err != nil {
			return err
		}
		if err := spec.Detail.Store(ctx, tx, account, 2, newRev, []byte(`{"id":2,"descricao":"Bolts","categoriaPai":{"id":1,"descricao":"Hardware"},"filhas":[]}`)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE replica.products p SET product_category_id=c.id FROM replica.product_categories c
		 WHERE p.account_id=$1 AND p.account_id=c.account_id AND c.olist_id=2`, account)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	g := e.start()
	g.authorize(first, second)
	group := readMCP(t, g, e.serviceToken, `{"entity":"products","accounts":["empresa_01"],"group_by":["category.id"],"count":true}`)
	if group.Error != nil || len(group.Rows) != 1 || !strings.Contains(string(group.Rows[0].Data), `"id":2,"label":"Hardware / Bolts"`) {
		t.Fatalf("category group = %+v", group)
	}
	selection := readMCP(t, g, e.serviceToken, `{"entity":"orders","accounts":["empresa_01","empresa_02"],"fields":["id"],"include":[{"relation":"items","limit":2,"match":true,"fields":["quantity"],"where":[{"field":"product.sku","operator":"eq","values":["000-A"]}]}]}`)
	if selection.Error != nil || len(selection.Rows) != 2 || selection.Rows[0].Account == selection.Rows[1].Account {
		t.Fatalf("product SKU selection = %+v", selection)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE replica.product_categories SET category_path=NULL WHERE account_id=$1 AND olist_id=2`, e.ids[first]); err != nil {
		t.Fatal(err)
	}
	legacy := readMCP(t, g, e.serviceToken, `{"entity":"products","accounts":["empresa_01"],"group_by":["category.id"],"count":true}`)
	if legacy.Error == nil || legacy.Error.Code != "data_not_ready" || !strings.Contains(legacy.Error.Message, "category.id") {
		t.Fatalf("unobserved category path = %+v", legacy)
	}
}
