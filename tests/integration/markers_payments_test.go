//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestMarkersAndOrderPayments(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	account := firstReplicaAccount
	const id = 42
	reserve := func() int64 {
		t.Helper()
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	spec := func(resource string) replica.ResourceSpec {
		t.Helper()
		found, ok := replica.ResourceByName(resource)
		if !ok || found.StoreMarkers == nil {
			t.Fatalf("%s has no marker store", resource)
		}
		return found
	}
	apply := func(store func(context.Context, replica.Tx, string, int64, int64, []byte) error, account string, revision int64, body string) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return store(ctx, tx, account, id, revision, []byte(body))
		}); err != nil {
			t.Fatal(err)
		}
	}
	detail := func(resource, account, body string) {
		t.Helper()
		apply(storeDetail(t, resource), account, reserve(), body)
	}
	markers := func(resource string, revision int64, body string) {
		t.Helper()
		apply(spec(resource).StoreMarkers, account, revision, body)
	}
	// rows reads the live rows as the replica reader sees them.
	rows := func(account, query string, want ...string) {
		t.Helper()
		tx, err := replica.BeginRead(ctx, pool, []string{account})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		result, err := tx.Query(ctx, query, id)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(result, pgx.RowTo[string])
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("rows %q, want %q: %v", got, want, err)
		}
	}
	const orderMarkerRows = `SELECT m.ordinal||':'||COALESCE(m.description,'-') FROM replica.order_markers m
 JOIN replica.orders p ON p.id=m.order_id AND p.account_id=m.account_id
 WHERE p.olist_id=$1 AND m.deleted_at IS NULL ORDER BY m.ordinal`
	const paymentRows = `SELECT concat_ws(',',m.ordinal,m.amount,COALESCE(m.payment_instrument_code::text,'-'),COALESCE(m.intermediary_tax_id,'-'),
 COALESCE(m.authorization_code,'-'),COALESCE(m.card_brand_code::text,'-')) FROM replica.order_integrated_payments m
 JOIN replica.orders p ON p.id=m.order_id AND p.account_id=m.account_id
 WHERE p.olist_id=$1 AND m.deleted_at IS NULL ORDER BY m.ordinal`
	const invoiceMarkerRows = `SELECT m.ordinal||':'||COALESCE(m.description,'-')||':'||COALESCE(m.color,'-') FROM replica.invoice_markers m
 JOIN replica.invoices p ON p.id=m.invoice_id AND p.account_id=m.account_id
 WHERE p.olist_id=$1 AND m.deleted_at IS NULL ORDER BY m.ordinal`
	const orderObserved = `SELECT (markers_checked_at IS NOT NULL)::text||','||(integrated_payments_checked_at IS NOT NULL)::text
 FROM replica.orders WHERE olist_id=$1`

	const full = `{"id":42,"numeroPedido":11,"marcadores":[{"descricao":"b"},{"descricao":"a"},{"descricao":"c"}],
 "pagamentosIntegrados":[{"valor":10.5,"tipoPagamento":3,"cnpjIntermediador":"synthetic","codigoAutorizacao":"A1","codigoBandeira":4},
 {"valor":2,"tipoPagamento":17}]}`
	const bare = `{"id":42,"numeroPedido":11}`
	storedMarkers := []string{"0:b", "1:a", "2:c"}
	storedPayments := []string{"0,10.5,3,synthetic,A1,4", "1,2,17,-,-,-"}

	detail("orders", account, bare)
	rows(account, orderObserved, "false,false")
	stale := reserve()
	detail("orders", account, full)
	rows(account, orderObserved, "true,true")
	rows(account, orderMarkerRows, storedMarkers...)
	rows(account, paymentRows, storedPayments...)
	rows(secondReplicaAccount, orderMarkerRows)
	rows(secondReplicaAccount, paymentRows)

	// A stale detail does not win the order, so it changes no row.
	apply(storeDetail(t, "orders"), account, stale, `{"id":42,"numeroPedido":11,"marcadores":[],"pagamentosIntegrados":[]}`)
	rows(account, orderMarkerRows, storedMarkers...)
	rows(account, paymentRows, storedPayments...)

	// An absent or null field is no observation.
	detail("orders", account, bare)
	detail("orders", account, `{"id":42,"numeroPedido":11,"marcadores":null,"pagamentosIntegrados":null}`)
	rows(account, orderMarkerRows, storedMarkers...)
	rows(account, paymentRows, storedPayments...)

	// One shorter array replaces the rows at once, and a position keeps no value
	// of the earlier record.
	detail("orders", account, `{"id":42,"numeroPedido":11,"marcadores":[{"descricao":"c"}],"pagamentosIntegrados":[{"valor":7}]}`)
	rows(account, orderMarkerRows, "0:c")
	rows(account, paymentRows, "0,7,-,-,-,-")

	// A detail that started before a newer marker response wins the order but
	// not the markers.
	older := reserve()
	markers("orders", reserve(), `[{"descricao":"route"},{"descricao":"second"}]`)
	apply(storeDetail(t, "orders"), account, older, full)
	rows(account, orderMarkerRows, "0:route", "1:second")
	rows(account, paymentRows, storedPayments...)
	markers("orders", older, `[]`)
	rows(account, orderMarkerRows, "0:route", "1:second")

	detail("orders", account, `{"id":42,"numeroPedido":11,"marcadores":[],"pagamentosIntegrados":[]}`)
	rows(account, orderMarkerRows)
	rows(account, paymentRows)
	rows(account, orderObserved, "true,true")

	// A returned position comes back to life.
	detail("orders", account, full)
	rows(account, orderMarkerRows, storedMarkers...)
	rows(account, paymentRows, storedPayments...)

	const invoice = `{"id":42,"marcadores":[{"descricao":"first","cor":"#111111"},{"descricao":"second","cor":"#222222"}]}`
	detail("invoices", account, invoice)
	rows(account, invoiceMarkerRows, "0:first:#111111", "1:second:#222222")
	detail("invoices", account, `{"id":42}`)
	rows(account, invoiceMarkerRows, "0:first:#111111", "1:second:#222222")
	// The marker route omits the color: it stays only with an unchanged label.
	markers("invoices", reserve(), `[{"descricao":"first"},{"descricao":"other"}]`)
	rows(account, invoiceMarkerRows, "0:first:#111111", "1:other:-")
	markers("invoices", reserve(), `[{"descricao":"first","cor":null}]`)
	rows(account, invoiceMarkerRows, "0:first:-")
	stale = reserve()
	detail("invoices", account, invoice)
	apply(storeDetail(t, "invoices"), account, stale, `{"id":42,"marcadores":[]}`)
	markers("invoices", stale, `[]`)
	rows(account, invoiceMarkerRows, "0:first:#111111", "1:second:#222222")
	detail("invoices", account, `{"id":42,"marcadores":[]}`)
	rows(account, invoiceMarkerRows)
	detail("invoices", account, invoice)

	// A marker array that a list item embeds is not authoritative: a row needs
	// two observations without it.
	list := func(body string) {
		t.Helper()
		invoiceSpec := spec("invoices")
		page := replica.ListPage{Items: []json.RawMessage{json.RawMessage(body)}}
		page.Page.Limit, page.Page.Total = 100, 1
		revision := reserve()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return invoiceSpec.StorePage(ctx, tx, account, page, revision, 0, true)
		}); err != nil {
			t.Fatal(err)
		}
	}
	const shorter = `{"id":42,"marcadores":[{"descricao":"first"}]}`
	list(shorter)
	rows(account, invoiceMarkerRows, "0:first:#111111", "1:second:#222222")
	list(shorter)
	rows(account, invoiceMarkerRows, "0:first:#111111")

	// Invoice integrated payments follow the rule of the order payments.
	const invoicePaymentRows = `SELECT concat_ws(',',m.ordinal,m.amount,COALESCE(m.payment_instrument_code::text,'-'),COALESCE(m.intermediary_tax_id,'-'),
 COALESCE(m.authorization_code,'-'),COALESCE(m.card_brand_code::text,'-')) FROM replica.invoice_integrated_payments m
 JOIN replica.invoices p ON p.id=m.invoice_id AND p.account_id=m.account_id
 WHERE p.olist_id=$1 AND m.deleted_at IS NULL ORDER BY m.ordinal`
	const invoicePayments = `{"id":42,"pagamentosIntegrados":[{"valor":10.5,"tipoPagamento":3,"cnpjIntermediador":"synthetic","codigoAutorizacao":"A1","codigoBandeira":4},
 {"valor":2,"tipoPagamento":17}]}`
	detail("invoices", account, invoicePayments)
	rows(account, invoicePaymentRows, storedPayments...)
	detail("invoices", account, `{"id":42,"pagamentosIntegrados":null}`)
	rows(account, invoicePaymentRows, storedPayments...)
	detail("invoices", account, `{"id":42,"pagamentosIntegrados":[{"valor":7}]}`)
	rows(account, invoicePaymentRows, "0,7,-,-,-,-")
	detail("invoices", account, `{"id":42,"pagamentosIntegrados":[]}`)
	rows(account, invoicePaymentRows)
	rows(account, `SELECT (integrated_payments_checked_at IS NOT NULL)::text FROM replica.invoices WHERE olist_id=$1`, "true")
	detail("invoices", account, invoicePayments)

	// A deleted parent takes its rows with it.
	for _, table := range []string{"orders", "invoices"} {
		if _, err := pool.Exec(ctx, `UPDATE replica.`+table+` SET deleted_at=statement_timestamp(),revision=$3 WHERE account_id=$1 AND olist_id=$2`,
			account, id, reserve()); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"order_markers", "order_integrated_payments", "invoice_markers", "invoice_integrated_payments"} {
		var live int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.`+table+` WHERE account_id=$1 AND deleted_at IS NULL`, account).Scan(&live); err != nil || live != 0 {
			t.Fatalf("%s: %d live rows after the parent deletion: %v", table, live, err)
		}
	}
}
