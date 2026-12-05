//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/jackc/pgx/v5"
)

func TestInvoiceOrigins(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	reader := replicasync.NewReadThrough(pool)
	invoice, _ := replica.ResourceByName("invoices")
	record := func(resource replica.ResourceSpec, id int64, body string) {
		t.Helper()
		rev, err := reader.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := reader.Record(ctx, firstReplicaAccount, resource.Detail.Operation, id, rev, nil, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	for i, test := range []struct{ kind, table, column, resource string }{
		{"venda", "orders", "origin_order_id", "orders"},
		{"pedido_compra", "purchase_orders", "origin_purchase_order_id", "purchase_orders"},
		{"notafiscal", "invoices", "origin_invoice_id", "invoices"},
		{"ordemservico", "service_orders", "origin_service_order_id", "service_orders"},
	} {
		t.Run(test.kind, func(t *testing.T) {
			source, target := int64(100+i), int64(200+i)
			record(invoice, source, fmt.Sprintf(`{"id":%d,"origem":{"tipo":%q,"id":%q}}`, source, test.kind, fmt.Sprint(target)))
			var local int64
			var listed bool
			err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT o.id,o.list_item IS NOT NULL FROM replica.invoices i JOIN replica.%s o ON o.account_id=i.account_id AND o.id=i.%s WHERE i.account_id=$1 AND i.olist_id=$2 AND o.olist_id=$3`, test.table, test.column), firstReplicaAccount, source, target).Scan(&local, &listed)
			if err != nil || listed {
				t.Fatalf("stub key %d, listed %t: %v", local, listed, err)
			}
			spec, _ := replica.ResourceByName(test.resource)
			record(spec, target, fmt.Sprintf(`{"id":%d,"numeroPedido":123}`, target))
			var after int64
			if err := pool.QueryRow(ctx, fmt.Sprintf(`SELECT id FROM replica.%s WHERE account_id=$1 AND olist_id=$2 AND detail IS NOT NULL`, test.table), firstReplicaAccount, target).Scan(&after); err != nil || after != local {
				t.Fatalf("enriched key %d, want %d: %v", after, local, err)
			}
		})
	}
	staleList, err := reader.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	staleDetail, err := reader.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	record(invoice, 500, `{"id":500,"origem":{"tipo":"venda","id":"501"}}`)
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return invoice.StorePage(ctx, tx, firstReplicaAccount, replica.ListPage{Items: []json.RawMessage{json.RawMessage(`{"id":500,"origem":{"tipo":"pedido_compra","id":"502"}}`)}}, staleList, 0, false)
	}); err != nil {
		t.Fatal(err)
	}
	if err := reader.Record(ctx, firstReplicaAccount, invoice.Detail.Operation, 500, staleDetail, nil, []byte(`{"id":500,"origem":{"tipo":"pedido_compra","id":"503"}}`)); err != nil {
		t.Fatal(err)
	}
	var originStillCurrent bool
	if err := pool.QueryRow(ctx, `SELECT origin_type_raw='venda' AND origin_id='501' AND origin_order_id IS NOT NULL AND origin_purchase_order_id IS NULL FROM replica.invoices WHERE account_id=$1 AND olist_id=500`, firstReplicaAccount).Scan(&originStillCurrent); err != nil || !originStillCurrent {
		t.Fatalf("stale invoice changed origin: %t %v", originStillCurrent, err)
	}
	record(invoice, 100, `{"id":100}`)
	var rawType, rawID string
	var linked bool
	check := func() {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT origin_type_raw,origin_id,origin_order_id IS NOT NULL FROM replica.invoices WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount).Scan(&rawType, &rawID, &linked); err != nil {
			t.Fatal(err)
		}
	}
	check()
	if rawType != "venda" || rawID != "200" || !linked {
		t.Fatalf("omission: %q %q %t", rawType, rawID, linked)
	}
	record(invoice, 100, `{"id":100,"origem":{"tipo":"future","id":"abc"}}`)
	check()
	if rawType != "future" || rawID != "abc" || linked {
		t.Fatalf("unknown: %q %q %t", rawType, rawID, linked)
	}
	record(invoice, 100, `{"id":100,"origem":null}`)
	var cleared bool
	if err := pool.QueryRow(ctx, `SELECT origin_type_raw IS NULL AND origin_id IS NULL AND origin_type IS NULL AND num_nonnulls(origin_order_id,origin_purchase_order_id,origin_invoice_id,origin_service_order_id)=0 FROM replica.invoices WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount).Scan(&cleared); err != nil || !cleared {
		t.Fatalf("clear %t: %v", cleared, err)
	}
	// The database enforces account isolation and one target independently of writers.
	if _, err := pool.Exec(ctx, `INSERT INTO replica.orders (account_id,olist_id,raw,revision) VALUES ($1,999,'{}',1)`, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(ctx, `UPDATE replica.invoices SET origin_order_id=(SELECT id FROM replica.orders WHERE account_id=$2 AND olist_id=999) WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")
	_, err = pool.Exec(ctx, `UPDATE replica.invoices SET origin_order_id=(SELECT id FROM replica.orders WHERE account_id=$1 AND olist_id=200),origin_purchase_order_id=(SELECT id FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=201) WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23514")
	_, err = pool.Exec(ctx, `UPDATE replica.invoices SET origin_invoice_id=id WHERE account_id=$1 AND olist_id=100`, firstReplicaAccount)
	requireReplicaSQLState(t, err, "23514")
}
