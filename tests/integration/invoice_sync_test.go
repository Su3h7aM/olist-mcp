//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestInvoiceSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	targetFields := map[string]map[string]string{
		"invoices": {"number": "text"}, "orders": {"order_number": "bigint"}, "purchase_orders": {"number": "text"}, "service_orders": {"service_order_number": "text"}, "products": {"price_amount": "numeric"}, "services": {"name": "text"}, "contacts": {"tax_id": "text"},
		"sellers": {"name": "text"}, "shipping_methods": {"type": "text"}, "freight_methods": {"code": "text"},
		"intermediaries": {"name": "text"}, "transaction_types": {"name": "text"}, "payment_forms": {"status": "text"},
		"payment_channels": {"type": "text"}, "ecommerce_channels": {"sales_channel": "text"},
	}
	var relations []replica.Relation
	for _, name := range []string{"invoices", "invoice_items", "invoice_installments", "invoice_integrated_payments"} {
		spec, ok := replica.ResourceByName(name)
		if !ok {
			t.Fatalf("missing registry entry for %s", name)
		}
		for _, relation := range spec.Relations {
			relations = append(relations, replica.Relation{SourceTable: name, SourceColumn: relation.Column,
				TargetTable: relation.Target.Name, TargetFields: targetFields[relation.Target.Name]})
		}
	}
	if err := replica.CheckRelations(ctx, pool, relations); err != nil {
		t.Fatal(err)
	}
	queue := jobs.NewQueue(pool)
	var missing atomic.Bool
	var detailCalls atomic.Int64
	var retryChild atomic.Int64
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/notas":
			if req.RawQuery != "limit=100&offset=0" {
				return nil, fmt.Errorf("unexpected invoice query %q", req.RawQuery)
			}
			if account == firstReplicaAccount && missing.Load() {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
			} else {
				body = `{"itens":[{"id":7,"numero":"007","tipo":"S","situacao":6,"dataEmissao":"2026-11-28","dataPrevista":"0000-00-00","valor":23.456,"cliente":{"id":33,"nome":"Customer"},"origem":{"tipo":"venda","id":"800"},"itens":[{"idItem":55,"idProduto":22,"quantidade":1.125}]}],"paginacao":{"limit":100,"offset":0,"total":1}}`
			}
		case "/notas/7":
			if account == firstReplicaAccount && missing.Load() {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			detailCalls.Add(1)
			body = `{"id":7,"numero":"007","observacoes":"Checked","valorIcms":2.345,"idFormaEnvio":14,"dataInclusao":"2026-11-28T12:00:00-03:00","itens":[{"idItem":55,"idProduto":22,"quantidade":1.125},{"idItem":null,"descricao":"Missing item ID","quantidade":0.5}],"marcadores":[{"descricao":"Summary","cor":"blue"}],"parcelas":[{"dias":7,"data":"2026-12-05","valor":12.375,"idFormaPagamento":"74","idMeioPagamento":"75"}],"pagamentosIntegrados":[{"valor":11.081,"tipoPagamento":3,"codigoBandeira":4}]}`
		case "/notas/7/itens/55":
			if retryChild.Add(1) == 1 {
				return &olist.Response{Status: http.StatusServiceUnavailable}, nil
			}
			body = `{"id":55,"valorUnitario":20.85,"tipo":"P","icms":{"valorImposto":0.123}}`
		case "/notas/7/marcadores":
			body = `[{"descricao":"Reviewed"}]`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	kind := replicasync.JobKind(replica.SyncedResource("invoices"))
	// listed runs one list cycle and waits until the load state records it.
	listed := func(account string, after time.Time) time.Time {
		t.Helper()
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind})
		if err != nil {
			t.Fatal(err)
		}
		if !after.IsZero() {
			if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE id=$1`, id); err != nil {
				t.Fatal(err)
			}
		}
		deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for deadline.Err() == nil {
			var finished time.Time
			if err := pool.QueryRow(deadline, `SELECT list_observed_at FROM replica_coverage
 WHERE account_id=$1 AND resource='invoices' AND initial_load_done AND list_observed_at>$2`, account, after).Scan(&finished); err == nil {
				return finished
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state string
		var checkpoint []byte
		_ = pool.QueryRow(ctx, `SELECT state,checkpoint FROM jobs WHERE id=$1`, id).Scan(&state, &checkpoint)
		t.Fatalf("invoice sync did not finish: state %s, checkpoint %s", state, checkpoint)
		return time.Time{}
	}
	run := func(account string, after time.Time) time.Time {
		t.Helper()
		finished := listed(account, after)
		waitDetailDrained(t, ctx, pool, account, replica.SyncedResource("invoices"))
		return finished
	}
	// The failed item read puts the invoice in backoff. The coverage keeps the
	// failure while the invoice waits.
	first := listed(firstReplicaAccount, time.Time{})
	var failure string
	var waiting bool
	if err := pool.QueryRow(ctx, `SELECT COALESCE(c.last_error,''), i.detail_pending FROM replica_row_failures f
 JOIN replica_coverage c ON c.account_id=f.account_id AND c.resource=f.resource
 JOIN replica.invoices i ON i.account_id=f.account_id AND i.olist_id=f.olist_id
 WHERE f.account_id=$1 AND f.resource='invoices'`, firstReplicaAccount).Scan(&failure, &waiting); err != nil || failure != "unexpected Olist response status" || !waiting {
		t.Fatalf("deferred invoice: coverage %q, pending %t: %v", failure, waiting, err)
	}
	expireRowBackoff(t, pool, replicasync.DetailJobKind(replica.SyncedResource("invoices")))
	waitDetailDrained(t, ctx, pool, firstReplicaAccount, replica.SyncedResource("invoices"))
	run(secondReplicaAccount, time.Time{})
	// The retry of a row reads its parent detail again.
	if detailCalls.Load() != 3 || retryChild.Load() != 3 {
		t.Fatalf("detail calls %d, item calls %d", detailCalls.Load(), retryChild.Load())
	}
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		var invoice, item, marker, contact, shipping, product, anonymous, origin, issuedAt string
		err := pool.QueryRow(ctx, `SELECT i.number||','||i.total_amount||','||i.icms_amount||','||i.issue_date,
 it.quantity||','||it.unit_price_amount||','||it.icms_tax_amount, marker.description,
 c.olist_id::text, s.olist_id::text, p.olist_id::text, n.description, i.origin_id,
 to_char(i.included_at AT TIME ZONE 'UTC','YYYY-MM-DD HH24:MI:SS')
 FROM replica.invoices i
 JOIN replica.invoice_markers marker ON (marker.account_id,marker.invoice_id)=(i.account_id,i.id) AND marker.ordinal=0 AND marker.deleted_at IS NULL
 JOIN replica.contacts c ON c.id=i.contact_id AND c.account_id=i.account_id
 JOIN replica.shipping_methods s ON s.id=i.shipping_method_id AND s.account_id=i.account_id
 JOIN replica.invoice_items it ON it.invoice_id=i.id AND it.account_id=i.account_id AND it.olist_id=55
 JOIN replica.products p ON p.id=it.product_id AND p.account_id=i.account_id
 JOIN replica.invoice_items n ON n.invoice_id=i.id AND n.account_id=i.account_id AND n.olist_id IS NULL
 WHERE i.account_id=$1 AND i.olist_id=7 AND i.expected_date IS NULL AND it.detail_loaded`, account).Scan(&invoice, &item, &marker, &contact, &shipping, &product, &anonymous, &origin, &issuedAt)
		if err != nil {
			t.Fatal(err)
		}
		if actual := strings.Join([]string{invoice, item, marker, contact, shipping, product, anonymous, origin, issuedAt}, "|"); actual != "007,23.456,2.345,2026-11-28|1.125,20.85,0.123|Reviewed|33|14|22|Missing item ID|800|2026-11-28 15:00:00" {
			t.Fatalf("invoice fields for %s: %s", account, actual)
		}
		var payments string
		err = pool.QueryRow(ctx, `SELECT a.days||','||a.date||','||a.amount||','||ty.olist_id||','||m.olist_id||','||b.amount||','||b.card_brand_code
 FROM replica.invoices i
 JOIN replica.invoice_installments a ON a.invoice_id=i.id
 JOIN replica.payment_forms ty ON ty.id=a.payment_form_id
 JOIN replica.payment_channels m ON m.id=a.payment_channel_id
 JOIN replica.invoice_integrated_payments b ON b.invoice_id=i.id WHERE i.account_id=$1 AND i.olist_id=7`, account).Scan(&payments)
		if err != nil || payments != "7,2026-12-05,12.375,74,75,11.081,4" {
			t.Fatalf("invoice payments for %s: %q err=%v", account, payments, err)
		}
		var status int64
		var itemType string
		if err := pool.QueryRow(ctx, `SELECT i.status,it.type FROM replica.invoices i JOIN replica.invoice_items it ON it.invoice_id=i.id
 WHERE i.account_id=$1 AND i.olist_id=7 AND it.olist_id=55`, account).Scan(&status, &itemType); err != nil || status != 6 || itemType != "P" {
			t.Fatalf("invoice status=%d item type=%q err=%v", status, itemType, err)
		}
	}
	missing.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		first = run(firstReplicaAccount, first)
		var deleted bool
		var missed, children int
		err := pool.QueryRow(ctx, `SELECT i.deleted_at IS NOT NULL, i.missed_scans,
 (SELECT count(*) FROM replica.invoice_items it WHERE it.invoice_id=i.id AND it.deleted_at IS NOT NULL)
 + (SELECT count(*) FROM replica.invoice_installments a WHERE a.invoice_id=i.id AND a.deleted_at IS NOT NULL)
 + (SELECT count(*) FROM replica.invoice_integrated_payments b WHERE b.invoice_id=i.id AND b.deleted_at IS NOT NULL)
 FROM replica.invoices i WHERE i.account_id=$1 AND i.olist_id=7`, firstReplicaAccount).Scan(&deleted, &missed, &children)
		if err != nil || missed != sweep || deleted != (sweep == 2) || children != (sweep-1)*4 {
			t.Fatalf("sweep %d: missed=%d deleted=%t child tombstones=%d err=%v", sweep, missed, deleted, children, err)
		}
	}
	var other int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.invoice_items WHERE account_id=$1 AND deleted_at IS NULL`, secondReplicaAccount).Scan(&other); err != nil || other != 2 {
		t.Fatalf("other account live children=%d err=%v", other, err)
	}
}
