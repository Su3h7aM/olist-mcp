//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// TestPickingSync covers parity group N, picking part: the account-wide list,
// the detail, the items it carries, the deletion of an omitted item and two
// accounts with the same Olist ID.
func TestPickingSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var omit atomic.Bool
	var details atomic.Int32
	accountName := func(account string) string {
		if account == secondReplicaAccount {
			return "second"
		}
		return "first"
	}
	listBody := func(name string) string {
		return fmt.Sprintf(`{"itens":[{"id":42,"situacao":"1","dataCriacao":"2026-11-20 08:00:00","dataSeparacao":"2026-11-21 09:00:00","dataCheckout":"2026-11-22 10:00:00","dataEmissao":"2026-11-20","idOrigemVinc":99,"objOrigemVinc":"external","cliente":{"id":7,"nome":"Customer %s"},"venda":{"id":11,"numero":123,"data":"2026-11-19","situacao":3},"notaFiscal":{"id":21,"numero":55,"dataEmissao":"2026-11-19","situacao":2},"ecommerce":{"id":3,"nome":"Marketplace","numeroPedidoEcommerce":"E-1","numeroPedidoCanalVenda":"C-1","canalVenda":"Channel"},"formaEnvio":{"id":5,"nome":"Carrier"}}],"paginacao":{"limit":100,"offset":0,"total":1}}`, name)
	}
	detailBody := func(name string) string {
		return fmt.Sprintf(`{"id":42,"situacao":2,"situacaoCheckout":2,"idUsuarioEmbalador":9,"formaFrete":"CIF","objOrigem":"sale","situacaoOrigem":4,"dataCriacao":"2026-11-20 08:00:00","dataSeparacao":"2026-11-21 09:00:00","dataCheckout":"2026-11-22 10:00:00","volumes":"2 boxes","cliente":{"id":7,"nome":"Customer %s"},"venda":{"id":11,"numero":123,"data":"2026-11-19","situacao":3},"notaFiscal":{"id":21,"numero":55,"dataEmissao":"2026-11-19","situacao":2},"ecommerce":{"id":3,"nome":"Marketplace","numeroPedidoEcommerce":"E-1","numeroPedidoCanalVenda":"C-1","canalVenda":"Channel"},"formaEnvio":{"id":5,"nome":"Carrier"},"itens":[{"produto":{"id":9,"sku":"P-9","descricao":"Product"},"quantidade":2.5,"unidade":"UN","localizacao":"A1","infoAdicional":"Fragile"},{"produto":{"id":10,"sku":"P-10","descricao":"Product two"},"quantidade":1,"unidade":"UN","localizacao":"B2"}]}`, name)
	}
	fetch := func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		name := accountName(account)
		var body string
		switch req.Path {
		case "/separacao":
			query, err := url.ParseQuery(req.RawQuery)
			if err != nil || query.Get("limit") != "100" || query.Get("offset") != "0" {
				return nil, fmt.Errorf("invalid picking pagination: %q", req.RawQuery)
			}
			if omit.Load() && account == firstReplicaAccount {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
			} else {
				body = listBody(name)
			}
		case "/separacao/42":
			if omit.Load() && account == firstReplicaAccount {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			details.Add(1)
			body = detailBody(name)
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	}
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, replicasync.Handlers(pool, fetch))
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	stopRunner := sync.OnceFunc(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(stopRunner)

	// The order is a full resource, so the picking key resolves only to a row
	// that the replica already holds.
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		if _, err := pool.Exec(ctx, `INSERT INTO replica.orders (account_id,olist_id,order_number,raw,revision)
 VALUES ($1,11,123,'{}',1)`, account); err != nil {
			t.Fatal(err)
		}
	}

	run := func(account string, after time.Time) time.Time {
		t.Helper()
		kind := replicasync.JobKind(replica.PickingOrders)
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: fmt.Sprintf("picking-%s-%d", account, time.Now().UnixNano())})
		if err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var latest time.Time
			err := pool.QueryRow(deadline, `SELECT list_observed_at FROM replica_coverage
 WHERE account_id=$1 AND resource=$2 AND initial_load_done AND last_error IS NULL AND list_observed_at>$3`,
				account, replica.PickingOrders.Name, after).Scan(&latest)
			if err == nil {
				waitDetailDrained(t, ctx, pool, account, replica.PickingOrders)
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state, checkpoint, lastError string
		_ = pool.QueryRow(ctx, `SELECT j.state,j.checkpoint::text,COALESCE(c.last_error,'') FROM jobs j
 LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$2 WHERE j.id=$1`,
			id, replica.PickingOrders.Name).Scan(&state, &checkpoint, &lastError)
		t.Fatalf("picking sync did not finish: state %s, checkpoint %s, error %s", state, checkpoint, lastError)
		return time.Time{}
	}

	firstSync := run(firstReplicaAccount, time.Time{})
	run(secondReplicaAccount, time.Time{})
	if got := details.Load(); got != 2 {
		t.Fatalf("picking detail calls = %d, want 2", got)
	}

	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount, secondReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT p.account_id::text,c.name,o.order_number,i.number,sh.name,ec.name,u.olist_id,
 p.status,p.checkout_status,p.freight_method,p.source_object,p.source_status,p.created_at::text,p.separated_at::text,
 p.checkout_at::text,p.issue_date::text,p.linked_source_id,p.linked_source_object,p.volumes,
 p.order_number,p.order_date::text,p.order_status,p.invoice_number,p.invoice_issue_date::text,p.invoice_status,
 p.ecommerce_name,p.ecommerce_order_number,p.sales_channel_order_number,p.sales_channel,p.shipping_method_name,
 p.detail IS NOT NULL,p.detail_pending
 FROM replica.picking_orders p
 JOIN replica.contacts c ON c.account_id=p.account_id AND c.id=p.contact_id
 JOIN replica.orders o ON o.account_id=p.account_id AND o.id=p.order_id
 JOIN replica.invoices i ON i.account_id=p.account_id AND i.id=p.invoice_id
 JOIN replica.shipping_methods sh ON sh.account_id=p.account_id AND sh.id=p.shipping_method_id
 JOIN replica.ecommerce_channels ec ON ec.account_id=p.account_id AND ec.id=p.ecommerce_channel_id
 JOIN replica.users u ON u.account_id=p.account_id AND u.id=p.user_id
 ORDER BY p.account_id`)
	if err != nil {
		t.Fatal(err)
	}
	type pickingRow struct {
		Account, Contact, OrderReference, InvoiceReference, Shipping, Ecommerce, Packer string
		Status, Checkout, Freight, SourceObject, SourceStatus, Created, Separated       string
		CheckoutAt, IssueDate                                                           string
		LinkedSourceID, LinkedSourceObject, Volumes                                     string
		OrderNumber, OrderDate, OrderStatus                                             string
		InvoiceNumber, InvoiceIssueDate, InvoiceStatus                                  string
		EcommerceName, EcommerceOrderNumber, ChannelOrderNumber, Channel, ShippingName  string
		Detail, Pending                                                                 bool
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[pickingRow])
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("picking rows = %d, want 2", len(got))
	}
	for i, row := range got {
		name := []string{"first", "second"}[i]
		if row.Account == "" || row.Contact != "Customer "+name || row.OrderReference != "123" || row.InvoiceReference != "55" ||
			row.Shipping != "Carrier" || row.Ecommerce != "Marketplace" || row.Packer != "9" {
			t.Fatalf("picking references for %s: %+v", name, row)
		}
		if row.Status != "picked" || row.Checkout != "checkout_blocked" || row.Freight != "CIF" ||
			row.SourceObject != "sale" || row.SourceStatus != "4" || row.Created != "2026-11-20 11:00:00+00" ||
			row.Separated != "2026-11-21 12:00:00+00" || row.CheckoutAt != "2026-11-22 13:00:00+00" ||
			row.IssueDate != "2026-11-20" || row.LinkedSourceID != "99" || row.LinkedSourceObject != "external" || row.Volumes != "2 boxes" {
			t.Fatalf("picking detail for %s: %+v", name, row)
		}
		if row.OrderNumber != "123" || row.OrderDate != "2026-11-19" || row.OrderStatus != "approved" ||
			row.InvoiceNumber != "55" || row.InvoiceIssueDate != "2026-11-19" || row.InvoiceStatus != "issued" ||
			row.EcommerceName != "Marketplace" || row.EcommerceOrderNumber != "E-1" ||
			row.ChannelOrderNumber != "C-1" || row.Channel != "Channel" || row.ShippingName != "Carrier" ||
			!row.Detail || row.Pending {
			t.Fatalf("picking summary for %s: %+v", name, row)
		}
	}
	var itemRows int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM replica.picking_order_items`).Scan(&itemRows); err != nil || itemRows != 4 {
		t.Fatalf("picking items = %d, %v, want 4", itemRows, err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	targets := map[string]map[string]string{
		"contacts":           {"id": "bigint", "name": "text"},
		"orders":             {"id": "bigint", "order_number": "bigint"},
		"invoices":           {"id": "bigint", "number": "text"},
		"shipping_methods":   {"id": "bigint", "name": "text"},
		"ecommerce_channels": {"id": "bigint", "name": "text"},
		"users":              {"id": "bigint", "name": "text"},
		"picking_orders":     {"id": "bigint", "status": "text"},
		"products":           {"id": "bigint", "description": "text", "sku": "text", "status": "text", "price": "numeric", "brand": "text"},
		"services":           {"id": "bigint", "name": "text"},
	}
	for _, name := range []string{replica.PickingOrders.Name, "picking_order_items"} {
		resource, ok := replica.ResourceByName(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		for _, relation := range resource.Relations {
			if err := replica.CheckRelations(ctx, pool, []replica.Relation{{
				SourceTable: resource.Name, SourceColumn: relation.Column,
				TargetTable: relation.Target.Name, TargetFields: targets[relation.Target.Name],
			}}); err != nil {
				t.Fatal(err)
			}
		}
	}

	_, err = pool.Exec(ctx, `UPDATE replica.picking_orders SET contact_id=(
 SELECT id FROM replica.contacts WHERE account_id=$2 ORDER BY olist_id LIMIT 1)
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")

	record := replicasync.NewReadThrough(pool)
	recordBody := func(body string) error {
		revision, err := record.Reserve(ctx)
		if err != nil {
			return err
		}
		return record.Record(ctx, firstReplicaAccount, replica.GetPickingOrder, 42, revision, nil, []byte(body))
	}
	twoItems := func(contact, product string) string {
		body := `{"id":42,"situacao":2`
		if contact != "" {
			body += `,"cliente":` + contact
		}
		body += `,"venda":{"id":11},"notaFiscal":{"id":21},"ecommerce":{"id":3},"formaEnvio":{"id":5},"itens":[`
		if product != "" {
			body += `{"produto":` + product + `,"quantidade":2.5}`
		} else {
			body += `{"quantidade":2.5}`
		}
		return body + `,{"produto":{"id":10},"quantidade":1}]}`
	}
	contactReference := func() *int64 {
		var id *int64
		if err := pool.QueryRow(ctx, `SELECT c.olist_id FROM replica.picking_orders p
 LEFT JOIN replica.contacts c ON c.account_id=p.account_id AND c.id=p.contact_id
 WHERE p.account_id=$1 AND p.olist_id=42`, firstReplicaAccount).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	productReference := func() *int64 {
		var id *int64
		if err := pool.QueryRow(ctx, `SELECT pr.olist_id FROM replica.picking_order_items i
 LEFT JOIN replica.products pr ON pr.account_id=i.account_id AND pr.id=i.product_id
 WHERE i.account_id=$1 AND i.ordinal=0`, firstReplicaAccount).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	assertReference := func(label string, got *int64, want int64) {
		t.Helper()
		if got == nil || *got != want {
			t.Fatalf("%s = %v, want %d", label, got, want)
		}
	}
	assertUnset := func(label string, got *int64) {
		t.Helper()
		if got != nil {
			t.Fatalf("%s = %d, want unset", label, *got)
		}
	}

	// An absent field keeps the key. Null and 0 clear it. A negative ID is
	// invalid.
	if err := recordBody(twoItems("", "")); err != nil {
		t.Fatal(err)
	}
	assertReference("absent contact", contactReference(), 7)
	assertReference("absent product", productReference(), 9)
	if err := recordBody(twoItems("null", "null")); err != nil {
		t.Fatal(err)
	}
	assertUnset("null contact", contactReference())
	assertUnset("null product", productReference())
	if err := recordBody(twoItems(`{"id":7}`, `{"id":9}`)); err != nil {
		t.Fatal(err)
	}
	assertReference("restored contact", contactReference(), 7)
	assertReference("restored product", productReference(), 9)
	if err := recordBody(twoItems(`{"id":0}`, `{"id":0}`)); err != nil {
		t.Fatal(err)
	}
	assertUnset("zero contact", contactReference())
	assertUnset("zero product", productReference())
	if err := recordBody(twoItems(`{"id":-1}`, `{"id":-1}`)); err == nil {
		t.Fatal("negative reference accepted")
	}
	if err := recordBody(twoItems(`{"id":7}`, `{"id":-1}`)); err == nil {
		t.Fatal("negative item product accepted")
	}
	// A bare ID uses the same rule as the object form.
	if err := recordBody(twoItems("0", "0")); err != nil {
		t.Fatal(err)
	}
	assertUnset("bare zero contact", contactReference())
	assertUnset("bare zero product", productReference())
	if err := recordBody(twoItems(`"0"`, `"0"`)); err != nil {
		t.Fatal(err)
	}
	assertUnset("bare text zero contact", contactReference())
	assertUnset("bare text zero product", productReference())
	if err := recordBody(twoItems("7", "9")); err != nil {
		t.Fatal(err)
	}
	assertReference("bare contact", contactReference(), 7)
	assertReference("bare product", productReference(), 9)
	if err := recordBody(twoItems(`"7"`, `"9"`)); err != nil {
		t.Fatal(err)
	}
	assertReference("bare text contact", contactReference(), 7)
	assertReference("bare text product", productReference(), 9)
	for _, body := range []string{
		twoItems("-1", `{"id":9}`),
		twoItems(`"-1"`, `{"id":9}`),
		twoItems(`"abc"`, `{"id":9}`),
		twoItems(`{"id":7}`, "-1"),
		twoItems(`{"id":7}`, `"-1"`),
		twoItems(`{"id":7}`, `"abc"`),
	} {
		if err := recordBody(body); err == nil {
			t.Fatalf("accepted a bare invalid reference %s", body)
		}
	}
	for _, body := range []string{
		twoItems(`{"id":"-1"}`, `{"id":9}`),
		twoItems(`{"id":"abc"}`, `{"id":9}`),
		twoItems(`{"id":7}`, `{"id":"-1"}`),
		twoItems(`{"id":7}`, `{"id":"abc"}`),
	} {
		if err := recordBody(body); err == nil {
			t.Fatalf("accepted text reference %s", body)
		}
	}

	// A detail that omits an item deletes it at once: the detail is the whole set.
	oneItem := fmt.Sprintf(`{"id":42,"situacao":2,"cliente":{"id":7,"nome":"Customer first"},"venda":{"id":11},"notaFiscal":{"id":21},"ecommerce":{"id":3},"formaEnvio":{"id":5},"itens":[%s]}`,
		`{"produto":{"id":9,"sku":"P-9","descricao":"Product"},"quantidade":2.5,"unidade":"UN","localizacao":"A1","infoAdicional":"Fragile"}`)
	assertItemMissing := func(missed int, deleted bool) {
		t.Helper()
		var gotMissed int
		var gotDeleted bool
		err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.picking_order_items
 WHERE account_id=$1 AND ordinal=1`, firstReplicaAccount).Scan(&gotMissed, &gotDeleted)
		if err != nil || gotMissed != missed || gotDeleted != deleted {
			t.Fatalf("missing picking item: missed=%d deleted=%t, want missed=%d deleted=%t: %v", gotMissed, gotDeleted, missed, deleted, err)
		}
	}
	if err := recordBody(oneItem); err != nil {
		t.Fatal(err)
	}
	assertItemMissing(1, true)

	// The list tombstone needs two complete sweeps without the record.
	latest := firstSync
	omit.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		latest = run(firstReplicaAccount, latest)
		var missed int
		var deleted, otherDeleted bool
		err := pool.QueryRow(ctx, `SELECT a.missed_scans,a.deleted_at IS NOT NULL,b.deleted_at IS NOT NULL
 FROM replica.picking_orders a JOIN replica.picking_orders b ON a.olist_id=b.olist_id
 WHERE a.account_id=$1 AND b.account_id=$2 AND a.olist_id=42`, firstReplicaAccount, secondReplicaAccount).Scan(&missed, &deleted, &otherDeleted)
		if err != nil || missed != sweep || deleted != (sweep == 2) || otherDeleted {
			t.Fatalf("sweep %d: missed %d, deleted %t, other deleted %t (%v)", sweep, missed, deleted, otherDeleted, err)
		}
	}
}
