//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestBusinessFieldMigration(t *testing.T) {
	ctx := t.Context()
	pool := replicaDatabaseBefore(t, "053_business_fields.sql")
	statements := []string{
		`INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`,
		`INSERT INTO replica.orders (account_id,olist_id,created_at,raw,list_item,detail,scan_revision,list_position,detail_checked_at,revision)
 SELECT account_id, id, date_text, jsonb_build_object('id',id,'data',date_text),
  jsonb_build_object('id',id,'dataCriacao',date_text), jsonb_build_object('id',id,'data',date_text), 1, id, now(), 1
 FROM (VALUES ($1::uuid,1,'2024-02-29'),($1,2,'2024-02-30'),($1,3,'2024-02'),($1,4,NULL),($2,1,'0000-00-00')) v(account_id,id,date_text)`,
		`INSERT INTO replica.orders_scan (account_id,revision,ready) VALUES ($1,1,true),($2,1,true)`,
		`INSERT INTO replica_coverage (account_id,resource,list_observed_at) VALUES ($1,'orders',now()),($2,'orders',now())`,
		`INSERT INTO replica.contacts (account_id,olist_id,tax_id,raw,revision)
 VALUES ($1,1,'12.345.678/0000-04','{}',1),($2,1,'12.345.678/0000-05','{}',1)`,
		`INSERT INTO replica.sellers (account_id,olist_id,list_item,raw,revision)
 VALUES ($1,1,'{"contato":{"cpfCnpj":"012.345.678-90"}}','{}',1),($2,1,'{"contato":{"cpfCnpj":"12.345.678/0000-04"}}','{}',1)`,
		`INSERT INTO replica.products (account_id,olist_id,sku,raw,revision) VALUES ($1,1,'','{}',1),($2,1,'keep','{}',1)`,
		`INSERT INTO replica.stock_items (account_id,olist_id,sku,raw,revision) VALUES ($1,1,E' \t','{}',1),($2,1,'keep','{}',1)`,
	}
	for _, sql := range statements {
		if _, err := pool.Exec(ctx, sql, firstReplicaAccount, secondReplicaAccount); err != nil {
			t.Fatal(err)
		}
	}
	orders := query.NewOrders(pool)
	readMirror := func(operation string, id int64) []byte {
		t.Helper()
		body, err := orders.Read(ctx, firstReplicaAccount, operation, id, nil)
		if err != nil || len(body) == 0 {
			t.Fatalf("read %s order %d: %v", operation, id, err)
		}
		return body
	}
	beforeList := readMirror(replica.ListOrders, 0)
	beforeDetail := readMirror(replica.GetOrder, 2)
	beforePredicates := businessPredicates(t, pool)
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeList, readMirror(replica.ListOrders, 0)) || !bytes.Equal(beforeDetail, readMirror(replica.GetOrder, 2)) {
		t.Fatal("migration changed stored mirror responses")
	}

	for _, row := range []struct {
		account      string
		id           int
		legacy, date string
	}{
		{firstReplicaAccount, 1, "2024-02-29", "2024-02-29"},
		{firstReplicaAccount, 2, "2024-02-30", ""},
		{firstReplicaAccount, 3, "2024-02", ""},
		{firstReplicaAccount, 4, "", ""},
		{secondReplicaAccount, 1, "0000-00-00", ""},
	} {
		var typed, raw string
		err := pool.QueryRow(ctx, `SELECT COALESCE(created_at::text,''), COALESCE(raw->>'data','')
 FROM replica.orders WHERE account_id=$1 AND olist_id=$2`, row.account, row.id).Scan(&typed, &raw)
		if err != nil || typed != row.date || raw != row.legacy {
			t.Fatalf("legacy order %s/%d has typed %q and raw %q: %v", row.account, row.id, typed, raw, err)
		}
	}
	checkBusinessValues(t, pool, `SELECT invalid_count::text FROM order_date_migration_counts WHERE account_id=$1`, "2", "1")
	checkBusinessValues(t, pool, `SELECT COALESCE(tax_id,'')||':'||tax_id_display FROM replica.contacts WHERE account_id=$1 AND olist_id=1`,
		"12345678000004:12.345.678/0000-04", ":12.345.678/0000-05")
	checkBusinessValues(t, pool, `SELECT COALESCE(cpf,'') FROM replica.sellers WHERE account_id=$1 AND olist_id=1`, "01234567890", "")
	checkBusinessValues(t, pool, `SELECT COALESCE(sku,'') FROM replica.products WHERE account_id=$1 AND olist_id=1`, "", "keep")
	checkBusinessValues(t, pool, `SELECT COALESCE(sku,'') FROM replica.stock_items WHERE account_id=$1 AND olist_id=1`, "", "keep")
	assertBusinessPredicates(t, pool, beforePredicates)
}

func checkBusinessValues(t *testing.T, pool *pgxpool.Pool, sql, first, second string) {
	t.Helper()
	for account, want := range map[string]string{firstReplicaAccount: first, secondReplicaAccount: second} {
		var got string
		if err := pool.QueryRow(t.Context(), sql, account).Scan(&got); err != nil || got != want {
			t.Fatalf("%s on %s = %q, want %q: %v", sql, account, got, want, err)
		}
	}
}

func TestBusinessFieldIngress(t *testing.T) {
	ctx := t.Context()
	pool := newOrderReplicaPool(t)
	first := firstReplicaAccount
	observe := func(resource, account, body string, id int64, detail bool) {
		t.Helper()
		spec, ok := replica.ResourceByName(resource)
		if !ok {
			t.Fatal(resource)
		}
		rev, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if detail {
				return spec.Detail.Store(ctx, tx, account, id, rev, []byte(body))
			}
			page := replica.ListPage{Items: []json.RawMessage{json.RawMessage(body)}}
			return spec.StorePage(ctx, tx, account, page, rev, 0, false)
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, form := range []struct{ input, want string }{
		{"2024-02-29", "2024-02-29"}, {"2024-2-29", ""}, {"2024-02-30", ""},
		{"0000-01-01", ""}, {"tomorrow", ""}, {"2024-02-29junk", ""},
	} {
		observe("orders", first, `{"id":1,"numeroPedido":12,"dataCriacao":`+jsonString(form.input)+`}`, 1, false)
		observe("orders", secondReplicaAccount, `{"id":1,"numeroPedido":12,"data":`+jsonString(form.input)+`}`, 1, true)
		checkBusinessValues(t, pool, `SELECT COALESCE(created_at::text,'') FROM replica.orders WHERE account_id=$1 AND olist_id=1`, form.want, form.want)
		body, err := query.NewOrders(pool).Read(ctx, secondReplicaAccount, replica.GetOrder, 1, nil)
		var detail struct{ Data string }
		if err != nil || json.Unmarshal(body, &detail) != nil || detail.Data != form.input {
			t.Fatalf("new detail mirror changed date %q: %s, %v", form.input, body, err)
		}
	}

	observe("contacts", first, `{"id":1,"cpfCnpj":"012.345.678-90"}`, 1, false)
	observe("contacts", secondReplicaAccount, `{"id":1,"cpfCnpj":"111.111.111-11"}`, 1, true)
	checkBusinessValues(t, pool, `SELECT COALESCE(tax_id,'') FROM replica.contacts WHERE account_id=$1 AND olist_id=1`, "01234567890", "")
	observe("contacts", first, `{"id":1,"cpfCnpj":"012.345.678-91"}`, 1, true)
	observe("contacts", secondReplicaAccount, `{"id":1,"cpfCnpj":"12.345.678/0000-04"}`, 1, false)
	checkBusinessValues(t, pool, `SELECT COALESCE(tax_id,'') FROM replica.contacts WHERE account_id=$1 AND olist_id=1`, "", "12345678000004")

	observe("sellers", first, `{"id":1,"contato":{"id":2,"cpfCnpj":"012.345.678-90"}}`, 1, false)
	observe("sellers", secondReplicaAccount, `{"id":1,"contato":{"id":2,"cpfCnpj":"12.345.678/0000-04"}}`, 1, false)
	checkBusinessValues(t, pool, `SELECT COALESCE(cpf,'') FROM replica.sellers WHERE account_id=$1 AND olist_id=1`, "01234567890", "")

	observe("products", first, `{"id":1,"sku":"keep"}`, 1, true)
	observe("products", first, `{"id":1,"sku":""}`, 1, true)
	observe("products", secondReplicaAccount, `{"id":1,"sku":"keep"}`, 1, false)
	observe("products", secondReplicaAccount, `{"id":1,"sku":" \t "}`, 1, false)
	checkBusinessValues(t, pool, `SELECT (sku IS NULL)::text FROM replica.products WHERE account_id=$1 AND olist_id=1`, "true", "true")
	observe("stock_items", first, `{"idProduto":1,"sku":"keep"}`, 1, false)
	observe("stock_items", first, `{"idProduto":1,"sku":" \t "}`, 1, false)
	observe("stock_items", secondReplicaAccount, `{"idProduto":1,"sku":"keep"}`, 1, false)
	observe("stock_items", first, `{"id":1,"codigo":"  "}`, 1, true)
	observe("stock_items", secondReplicaAccount, `{"id":1,"codigo":"detail-code"}`, 1, true)
	checkBusinessValues(t, pool, `SELECT COALESCE(sku,'')||':'||COALESCE(code,'') FROM replica.stock_items WHERE account_id=$1 AND olist_id=1`, ":", "keep:detail-code")
}

func jsonString(value string) string {
	body, _ := json.Marshal(value)
	return string(body)
}

type businessPredicate struct{ Operators, Format string }

func businessPredicates(t *testing.T, pool *pgxpool.Pool) map[string]businessPredicate {
	t.Helper()
	reader, err := query.NewTypedReader(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	grants := make(map[string]policy.ModuleGrant)
	for _, module := range catalog.Modules() {
		if (catalog.Scope{Module: module, Capability: catalog.Read}).Offered() {
			grants[module] = policy.ModuleGrant{Level: catalog.Read}
		}
	}
	credential := &policy.Credential{ID: "fixture", Accounts: map[string]map[string]policy.ModuleGrant{"first": grants}}
	predicates := make(map[string]businessPredicate)
	for _, entity := range reader.ReadEntities(credential) {
		description := reader.DescribeRead(credential, entity)
		if description == nil {
			t.Fatalf("missing description for %s", entity)
		}
		body, err := json.Marshal(description.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema jsonschema.Schema
		if err := json.Unmarshal(body, &schema); err != nil {
			t.Fatal(err)
		}
		if schema.Properties["entity"] == nil {
			t.Fatalf("missing input schema for %s", entity)
		}
		where := schema.Properties["where"]
		if where == nil {
			continue
		}
		if where.Items == nil || len(where.Items.OneOf) == 0 {
			t.Fatalf("missing predicate choices for %s", entity)
		}
		for _, entry := range where.Items.OneOf {
			var operators []string
			for _, op := range entry.Properties["operator"].Enum {
				operators = append(operators, op.(string))
			}
			predicate := businessPredicate{strings.Join(operators, ","), entry.Properties["values"].Items.Format}
			for _, value := range entry.Properties["field"].Enum {
				name := value.(string)
				if !strings.Contains(name, ".") {
					predicates[entity+"."+name] = predicate
				}
			}
		}
	}
	return predicates
}

func assertBusinessPredicates(t *testing.T, pool *pgxpool.Pool, before map[string]businessPredicate) {
	t.Helper()
	dateFields := strings.Fields(`orders.created_at receivables.issue_date receivables.due_date payables.issue_date payables.due_date
 invoices.issue_date invoices.expected_date cash_entries.date cash_entries.accrual_date bank_statements.date
 quotes.date quotes.next_contact_at purchase_orders.date purchase_orders.expected_date service_orders.date
 service_orders.expected_date service_orders.completed_at contacts.created_at shipments.date picking_orders.issue_date picking_orders.order_date`)
	keyFields := strings.Fields(`receivables.status receivables.document_number payables.status payables.document_number invoices.status invoices.type
 cash_entries.type quotes.status quotes.quote_number purchase_orders.status purchase_orders.number service_orders.status service_orders.service_order_number
 contacts.status contacts.tax_id products.status products.sku stock_items.sku stock_items.code picking_orders.status sellers.cpf`)
	want := maps.Clone(before)
	for _, field := range dateFields {
		format := "date"
		if field == "contacts.created_at" || field == "service_orders.expected_date" {
			format = "date-time"
		}
		want[field] = businessPredicate{"eq,in,gte,lte", format}
	}
	for _, field := range keyFields {
		want[field] = businessPredicate{"eq,in", ""}
	}
	// The order_items root (0134) exposes the indexed generated line total as a numeric range predicate.
	want["order_items.line_total"] = businessPredicate{"eq,in,gte,lte", ""}
	got := businessPredicates(t, pool)
	for _, field := range slices.Sorted(maps.Keys(want)) {
		if got[field] != want[field] {
			t.Errorf("%s predicate = %+v, want %+v", field, got[field], want[field])
		}
		delete(got, field)
	}
	if len(got) != 0 {
		t.Errorf("unexpected predicates: %v", got)
	}
	for _, field := range dateFields {
		table, column, _ := strings.Cut(field, ".")
		var count int
		err := pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_indexes WHERE schemaname='replica' AND tablename=$1
 AND indexdef LIKE '% USING btree (account_id, ' || $2 || ' DESC NULLS LAST, olist_id)'`, table, column).Scan(&count)
		if err != nil || count != 1 {
			t.Errorf("%s has %d unconditional date indexes in the required order: %v", field, count, err)
		}
	}
}
