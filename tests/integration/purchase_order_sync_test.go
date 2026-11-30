//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestPurchaseOrderSync(t *testing.T) {
	ctx := t.Context()
	pool := newOrderReplicaPool(t)
	queue := jobs.NewQueue(pool)
	kind := replicasync.JobKind(replica.PurchaseOrders)
	var mu sync.Mutex
	sweeps := map[string]int{}
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		params, _ := url.ParseQuery(req.RawQuery)
		switch {
		case req.Path == "/ordem-compra":
			if params.Get("limit") != "100" || params.Get("offset") != "0" {
				return nil, errors.New("wrong purchase order page")
			}
			sweeps[account]++
			items := []string{purchaseOrderBody(account, 1, false)}
			if sweeps[account] == 1 {
				items = append(items, purchaseOrderBody(account, 2, false))
			}
			if sweeps[account] > 1 {
				items[0] = strings.Replace(items[0], `"situacao":0`, `"situacao":"future_status"`, 1)
			}
			body := fmt.Sprintf(`{"extra":true,"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, strings.Join(items, ","), len(items))
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
		case strings.HasPrefix(req.Path, "/ordem-compra/"):
			id, err := strconv.ParseInt(strings.TrimPrefix(req.Path, "/ordem-compra/"), 10, 64)
			if err != nil || id < 1 || id > 2 {
				return nil, errors.New("unexpected purchase order detail")
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(purchaseOrderBody(account, id, true))}, nil
		case strings.HasPrefix(req.Path, "/contatos/"), strings.HasPrefix(req.Path, "/produtos/"),
			strings.HasPrefix(req.Path, "/categorias/"), strings.HasPrefix(req.Path, "/notas/"):
			// The embedded reference is readable, but this fake account cannot open
			// the referenced resource on its own.
			return &olist.Response{Status: http.StatusForbidden}, nil
		default:
			return nil, errors.New("unexpected sync path")
		}
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	finished := make(chan error, 1)
	go func() { finished <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		stop()
		if err := <-finished; err != nil {
			t.Error(err)
		}
	})
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind}); err != nil {
			t.Fatal(err)
		}
	}
	firstLatest := waitPurchaseSync(t, pool, kind, firstReplicaAccount, time.Unix(0, 0))
	waitPurchaseSync(t, pool, kind, secondReplicaAccount, time.Unix(0, 0))

	t.Run("percent discount", func(t *testing.T) {
		var discount string
		if err := pool.QueryRow(ctx, `SELECT discount::text FROM replica.purchase_orders
 WHERE account_id=$1 AND olist_id=2`, firstReplicaAccount).Scan(&discount); err != nil || discount != "10.5" {
			t.Fatalf("percent discount = %q, want 10.5: %v", discount, err)
		}
	})

	t.Run("typed detail and embedded item", func(t *testing.T) {
		var status, number, date, discount, freight, productTotal, total, expectedDate, freightPayer string
		var notes, internalNotes, pvFreight, installmentID, ledgerID, quantity, unitPrice, ipi, sku string
		var installmentNumber, days, dueDate, amount, paymentMethod, installmentNotes string
		var contactID, categoryID, invoiceID int64
		err := pool.QueryRow(ctx, `SELECT p.status,p.number,p.date::text,p.discount::text,p.freight::text,
 p.product_total::text,p.total::text,p.expected_date::text,p.freight_payer,p.notes,p.internal_notes,p.freight_amount::text,
 inst.olist_id::text,COALESCE(inst.accounting_account_id::text,''),inst.number::text,inst.days::text,inst.due_date::text,
 inst.amount::text,inst.payment_method,inst.notes,
 c.olist_id,pc.olist_id,inv.olist_id,i.quantity::text,i.unit_price::text,i.ipi::text,pr.sku
 FROM replica.purchase_orders p
 JOIN replica.contacts c ON c.id=p.contact_id
 JOIN replica.product_categories pc ON pc.id=p.product_category_id
 JOIN replica.invoices inv ON inv.id=p.invoice_id
 JOIN replica.purchase_order_items i ON i.purchase_order_id=p.id
 JOIN replica.purchase_order_installments inst ON inst.purchase_order_id=p.id AND inst.olist_id=101
 JOIN replica.products pr ON pr.id=i.product_id
 WHERE p.account_id=$1 AND p.olist_id=1 AND i.ordinal=0`, firstReplicaAccount).Scan(
			&status, &number, &date, &discount, &freight, &productTotal, &total, &expectedDate, &freightPayer,
			&notes, &internalNotes, &pvFreight, &installmentID, &ledgerID, &installmentNumber, &days, &dueDate,
			&amount, &paymentMethod, &installmentNotes, &contactID, &categoryID, &invoiceID,
			&quantity, &unitPrice, &ipi, &sku)
		if err != nil {
			t.Fatal(err)
		}
		if status == "" || number != "PO-1" || date != "2026-11-30" || discount != "1234.56" || freight != "10.00" ||
			productTotal != "100.50" || total != "110.00" || expectedDate != "2026-12-15" || freightPayer == "" ||
			notes != "supplier note" || internalNotes != "internal note" || pvFreight != "12.34" || installmentID != "101" || ledgerID != "" ||
			installmentNumber != "1" || days != "30" || dueDate != "2026-12-31" || amount != "1234.56" || paymentMethod == "" || installmentNotes != "first" ||
			contactID != 7 || categoryID != 5 || invoiceID != 9 || quantity != "2.50" || unitPrice != "10.25" || ipi != "0.50" || sku != "SKU-first" {
			t.Fatalf("unexpected purchase order: %q %q %q %q %q %q %q %q %q %q %q %q %q %q %q %q %q %q %q %q %d %d %d %q %q %q %q",
				status, number, date, discount, freight, productTotal, total, expectedDate, freightPayer,
				notes, internalNotes, pvFreight, installmentID, ledgerID, installmentNumber, days, dueDate,
				amount, paymentMethod, installmentNotes, contactID, categoryID, invoiceID,
				quantity, unitPrice, ipi, sku)
		}
	})

	t.Run("MCP describes discounts and reads installments through the parent", func(t *testing.T) {
		reader, err := query.NewTypedReader(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		scope := catalog.Scope{Module: "purchase_orders", Capability: catalog.Read}
		credential := &policy.Credential{ID: "purchase-reader", Accounts: map[string]map[catalog.Scope]policy.Grant{
			"first": {scope: nil},
		}}
		description, err := json.Marshal(reader.DescribeRead(credential, replica.PurchaseOrders.Name))
		if err != nil || !strings.Contains(string(description), `"description":"A 10% discount reads 10.","enum":["discount"]`) {
			t.Fatalf("purchase order schema does not describe percentage discounts: %v", err)
		}
		page, err := reader.Read(ctx, credential, []byte(`{"entity":"purchase_orders","accounts":["first"],"id":1,"fields":["id"],"include":[{"relation":"installments","fields":["id","amount","payment_method","accounting_account_id"],"limit":2}]}`), query.ReadActions{
			Resolve: func(context.Context, string) (string, error) { return firstReplicaAccount, nil },
			Demand:  func(context.Context, string, replica.Resource) (time.Duration, error) { return time.Minute, nil },
		})
		if err != nil || len(page.Rows) != 1 {
			t.Fatalf("installment read: rows=%d error=%v", len(page.Rows), err)
		}
		var row map[string]any
		if err := json.Unmarshal(page.Rows[0].Data, &row); err != nil {
			t.Fatal(err)
		}
		installments := readChildPage(t, row, "installments")
		if len(installments.Rows) != 2 || *installments.HasMore {
			t.Fatalf("installments = %#v", row["installments"])
		}
		first := installments.Rows[0]
		amount, ok := first["amount"].(map[string]any)
		if first["id"] != float64(101) || !ok || amount["amount"] != "1234.56" || amount["currency"] != "BRL" || first["payment_method"] != "pix" || first["accounting_account_id"] != nil {
			t.Fatalf("first installment = %#v", first)
		}
	})

	t.Run("installment replacement and removal use Olist IDs", func(t *testing.T) {
		items := `[{"produto":{"id":11,"sku":"SKU-first","descricao":"Product"},"quantidade":"2,50","preco":"10,25"}]`
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 1, fmt.Sprintf(`{"id":1,"itens":%s,"parcelas":[{"id":103,"meioPagamento":17},{"id":102,"meioPagamento":15}]}`, items))
		var replaced bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM replica.purchase_order_installments i
 JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=1 AND i.olist_id=103 AND i.missed_scans=0)`, firstReplicaAccount).Scan(&replaced); err != nil || !replaced {
			t.Fatalf("replacement installment 103 was not stored: %t, %v", replaced, err)
		}
		var missed101 int
		var deleted101 bool
		if err := pool.QueryRow(ctx, `SELECT i.missed_scans,i.deleted_at IS NOT NULL FROM replica.purchase_order_installments i
 JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=1 AND i.olist_id=101`, firstReplicaAccount).Scan(&missed101, &deleted101); err != nil || missed101 != 1 || deleted101 {
			t.Fatalf("replaced installment 101: missed=%d deleted=%t: %v", missed101, deleted101, err)
		}

		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 1, fmt.Sprintf(`{"id":1,"itens":%s,"parcelas":[{"id":102,"meioPagamento":15}]}`, items))
		var missed102, missed103, finalMissed101 int
		var deleted102, deleted103, finalDeleted101 bool
		if err := pool.QueryRow(ctx, `SELECT
 (SELECT i.missed_scans FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=1 AND i.olist_id=102),
 (SELECT i.deleted_at IS NOT NULL FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=1 AND i.olist_id=102),
 (SELECT i.missed_scans FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=1 AND i.olist_id=103),
 (SELECT i.deleted_at IS NOT NULL FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=1 AND i.olist_id=103),
 (SELECT i.missed_scans FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=1 AND i.olist_id=101),
 (SELECT i.deleted_at IS NOT NULL FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=1 AND i.olist_id=101)`, firstReplicaAccount).Scan(&missed102, &deleted102, &missed103, &deleted103, &finalMissed101, &finalDeleted101); err != nil || missed102 != 0 || deleted102 || missed103 != 1 || deleted103 || finalMissed101 != 2 || !finalDeleted101 {
			t.Fatalf("removed first installment: 102=%d/%t 103=%d/%t 101=%d/%t: %v", missed102, deleted102, missed103, deleted103, finalMissed101, finalDeleted101, err)
		}
	})

	t.Run("same upstream ID stays in its account", func(t *testing.T) {
		for _, test := range []struct{ account, sku string }{
			{firstReplicaAccount, "SKU-first"}, {secondReplicaAccount, "SKU-second"},
		} {
			var sku string
			if err := pool.QueryRow(ctx, `SELECT pr.sku FROM replica.purchase_orders p
 JOIN replica.purchase_order_items i ON i.purchase_order_id=p.id JOIN replica.products pr ON pr.id=i.product_id
 WHERE p.account_id=$1 AND p.olist_id=1 AND i.ordinal=0`, test.account).Scan(&sku); err != nil || sku != test.sku {
				t.Fatalf("%s product = %q, %v", test.account, sku, err)
			}
		}
		var zeroInvoice int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=2 AND invoice_id IS NOT NULL`, firstReplicaAccount).Scan(&zeroInvoice); err != nil || zeroInvoice != 0 {
			t.Fatalf("zero invoice reference was kept: %d, %v", zeroInvoice, err)
		}
	})

	t.Run("marker route stores its array", func(t *testing.T) {
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		if err := replicasync.NewReadThrough(pool).Record(ctx, firstReplicaAccount, replica.GetPurchaseOrderMarkers, 1, revision, nil, []byte(`[{"descricao":"Review","extra":true}]`)); err != nil {
			t.Fatal(err)
		}
		var marker string
		if err := pool.QueryRow(ctx, `SELECT markers->0->>'descricao' FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount).Scan(&marker); err != nil || marker != "Review" {
			t.Fatalf("marker = %q, %v", marker, err)
		}
	})

	t.Run("references distinguish absent null and zero", func(t *testing.T) {
		assertSet := func(want bool) {
			t.Helper()
			var contact, category, invoice, product bool
			if err := pool.QueryRow(ctx, `SELECT p.contact_id IS NOT NULL,p.product_category_id IS NOT NULL,
 p.invoice_id IS NOT NULL,i.product_id IS NOT NULL FROM replica.purchase_orders p
 JOIN replica.purchase_order_items i ON i.purchase_order_id=p.id
 WHERE p.account_id=$1 AND p.olist_id=1 AND i.ordinal=0`, firstReplicaAccount).Scan(&contact, &category, &invoice, &product); err != nil {
				t.Fatal(err)
			}
			if contact != want || category != want || invoice != want || product != want {
				t.Fatalf("references = %t %t %t %t, want %t", contact, category, invoice, product, want)
			}
		}
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 1, `{"id":1,"itens":[{"quantidade":2}]}`)
		assertSet(true)
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 1, `{"id":1,"contato":null,"categoria":null,"notaFiscal":null,"itens":[{"produto":null,"quantidade":2}]}`)
		assertSet(false)
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 1, purchaseOrderBody(firstReplicaAccount, 1, true))
		assertSet(true)
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 1, `{"id":1,"contato":0,"categoria":0,"notaFiscal":0,"itens":[{"produto":0,"quantidade":2}]}`)
		assertSet(false)
	})

	t.Run("duplicate installment IDs are rejected", func(t *testing.T) {
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		body := `{"id":1,"itens":[],"parcelas":[{"id":301,"meioPagamento":17},{"id":301,"meioPagamento":15}]}`
		if err := replicasync.NewReadThrough(pool).Record(ctx, firstReplicaAccount, replica.GetPurchaseOrder, 1, revision, nil, []byte(body)); err == nil {
			t.Fatal("duplicate installment IDs were accepted")
		}
		revision, err = replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		body = `{"id":2,"itens":[],"parcelas":[{"id":101,"meioPagamento":17}]}`
		if err := replicasync.NewReadThrough(pool).Record(ctx, firstReplicaAccount, replica.GetPurchaseOrder, 2, revision, nil, []byte(body)); err == nil {
			t.Fatal("an installment ID moved to another purchase order")
		}
	})

	t.Run("null collections keep stored rows", func(t *testing.T) {
		var beforeItems, beforeInstallments int64
		if err := pool.QueryRow(ctx, `SELECT COALESCE(items_revision,0),COALESCE(installments_revision,0)
 FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=2`, firstReplicaAccount).Scan(&beforeItems, &beforeInstallments); err != nil {
			t.Fatal(err)
		}
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 2, `{"id":2,"itens":null,"parcelas":null}`)
		var items, installments int
		var afterItems, afterInstallments int64
		var pending bool
		if err := pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM replica.purchase_order_items i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=2 AND i.deleted_at IS NULL),
 (SELECT count(*) FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=2 AND i.deleted_at IS NULL),
 (SELECT detail_pending FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=2),
 (SELECT COALESCE(items_revision,0) FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=2),
 (SELECT COALESCE(installments_revision,0) FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=2)`, firstReplicaAccount).Scan(&items, &installments, &pending, &afterItems, &afterInstallments); err != nil || items == 0 || installments == 0 || pending {
			t.Fatalf("null collections: items=%d installments=%d pending=%t: %v", items, installments, pending, err)
		}
		// A null collection is no observation: the stored rows stay and the
		// observations keep the revision of the last array.
		if afterItems != beforeItems || afterInstallments != beforeInstallments || afterItems == 0 || afterInstallments == 0 {
			t.Fatalf("null collections moved the observations: items=%d (was %d) installments=%d (was %d)",
				afterItems, beforeItems, afterInstallments, beforeInstallments)
		}
	})

	t.Run("collection observations follow arrays only", func(t *testing.T) {
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 7, `{"id":7,"itens":[{"quantidade":1}],"parcelas":[{"id":701,"meioPagamento":17}]}`)
		if _, err := pool.Exec(ctx, `UPDATE replica.purchase_orders SET items_checked_at=NULL,items_revision=NULL,
 installments_checked_at=NULL,installments_revision=NULL WHERE account_id=$1 AND olist_id=7`, firstReplicaAccount); err != nil {
			t.Fatal(err)
		}
		// A null collection sets nothing: the stored rows stay and the parent
		// keeps no observation of either collection.
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 7, `{"id":7,"itens":null,"parcelas":null}`)
		var items, installments int
		var itemsObserved, installmentsObserved bool
		if err := pool.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM replica.purchase_order_items i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=7 AND i.deleted_at IS NULL),
 (SELECT count(*) FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=7 AND i.deleted_at IS NULL),
 (SELECT items_checked_at IS NOT NULL FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=7),
 (SELECT installments_checked_at IS NOT NULL FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=7)`, firstReplicaAccount).Scan(&items, &installments, &itemsObserved, &installmentsObserved); err != nil || items != 1 || installments != 1 || itemsObserved || installmentsObserved {
			t.Fatalf("null collections: items=%d installments=%d observed=%t/%t: %v", items, installments, itemsObserved, installmentsObserved, err)
		}
		// An empty array is an observed empty collection: it sets both
		// observations to the detail revision and reconciles the rows.
		recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 7, `{"id":7,"itens":[],"parcelas":[]}`)
		var itemsRevision, installmentsRevision, parentRevision int64
		var itemMissed, installmentMissed int
		if err := pool.QueryRow(ctx, `SELECT items_revision,installments_revision,revision,
 (SELECT i.missed_scans FROM replica.purchase_order_items i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=7 AND i.ordinal=0),
(SELECT i.missed_scans FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=7 AND i.olist_id=701)
 FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=7`,
			firstReplicaAccount).Scan(&itemsRevision, &installmentsRevision, &parentRevision, &itemMissed, &installmentMissed); err != nil ||
			itemsRevision != parentRevision || installmentsRevision != parentRevision || itemMissed != 1 || installmentMissed != 1 {
			t.Fatalf("empty collections: items=%d installments=%d parent=%d missed=%d/%d: %v",
				itemsRevision, installmentsRevision, parentRevision, itemMissed, installmentMissed, err)
		}
	})

	t.Run("same revision does not reconcile children twice", func(t *testing.T) {
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		if err := replicasync.NewReadThrough(pool).Record(ctx, firstReplicaAccount, replica.GetPurchaseOrder, 2, revision, nil, []byte(`{"id":2,"itens":null,"parcelas":null}`)); err != nil {
			t.Fatal(err)
		}
		if err := replicasync.NewReadThrough(pool).Record(ctx, firstReplicaAccount, replica.GetPurchaseOrder, 2, revision, nil, []byte(`{"id":2,"itens":[],"parcelas":[]}`)); err != nil {
			t.Fatal(err)
		}
		var itemMissed, installmentMissed int
		if err := pool.QueryRow(ctx, `SELECT
 (SELECT i.missed_scans FROM replica.purchase_order_items i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=2 AND i.ordinal=0),
 (SELECT i.missed_scans FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=2 AND i.olist_id=201)`, firstReplicaAccount).Scan(&itemMissed, &installmentMissed); err != nil || itemMissed != 0 || installmentMissed != 0 {
			t.Fatalf("same revision reconciled children: item=%d installment=%d: %v", itemMissed, installmentMissed, err)
		}
	})

	t.Run("empty arrays reconcile children", func(t *testing.T) {
		for scan := 1; scan <= 2; scan++ {
			recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 2, `{"id":2,"itens":[],"parcelas":[]}`)
			var itemMissed, installmentMissed int
			var itemDeleted, installmentDeleted bool
			if err := pool.QueryRow(ctx, `SELECT
 (SELECT i.missed_scans FROM replica.purchase_order_items i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=2 AND i.ordinal=0),
 (SELECT i.deleted_at IS NOT NULL FROM replica.purchase_order_items i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=2 AND i.ordinal=0),
 (SELECT i.missed_scans FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=2 AND i.olist_id=201),
 (SELECT i.deleted_at IS NOT NULL FROM replica.purchase_order_installments i JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.olist_id=2 AND i.olist_id=201)`, firstReplicaAccount).Scan(&itemMissed, &itemDeleted, &installmentMissed, &installmentDeleted); err != nil || itemMissed != scan || installmentMissed != scan || itemDeleted != (scan == 2) || installmentDeleted != (scan == 2) {
				t.Fatalf("empty collection %d: item=%d/%t installment=%d/%t: %v", scan, itemMissed, itemDeleted, installmentMissed, installmentDeleted, err)
			}
		}
	})

	t.Run("two sweeps tombstone the parent and its item", func(t *testing.T) {
		latest := firstLatest
		for scan := 1; scan <= 2; scan++ {
			latest = advancePurchaseSync(t, pool, kind, firstReplicaAccount, latest)
			var missed int
			var deleted bool
			if err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.purchase_orders
 WHERE account_id=$1 AND olist_id=2`, firstReplicaAccount).Scan(&missed, &deleted); err != nil || missed != scan || deleted != (scan == 2) {
				t.Fatalf("scan %d: missed=%d deleted=%t: %v", scan, missed, deleted, err)
			}
		}
		var visible int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.purchase_order_items i
 JOIN replica.purchase_orders p ON p.id=i.purchase_order_id WHERE p.account_id=$1 AND p.deleted_at IS NULL`, firstReplicaAccount).Scan(&visible); err != nil || visible != 1 {
			t.Fatalf("items of a live purchase order = %d, %v", visible, err)
		}
		var otherDeleted bool
		if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=2`, secondReplicaAccount).Scan(&otherDeleted); err != nil || otherDeleted {
			t.Fatalf("the other account lost its row: %t, %v", otherDeleted, err)
		}
	})
}

func purchaseOrderBody(account string, id int64, detail bool) string {
	sku := "SKU-second"
	if account == firstReplicaAccount {
		sku = "SKU-first"
	}
	status := `0`
	if detail {
		status = `"0"`
	}
	invoice := `{"id":0}`
	if id == 1 {
		invoice = `{"id":9,"numero":"INV-9","dataEmissao":"2026-11-30","valor":"100.50","natureza":"Compra"}`
	}
	discount := "10%"
	if id == 2 {
		discount = "10,5%"
	} else if detail {
		discount = "1.234,56"
	}
	extra := ""
	if detail {
		base := id * 100
		extra = fmt.Sprintf(`,"pvFrete":12.34,"parcelas":[{"id":%d,"numero":1,"dias":30,"dataVencimento":"2026-12-31","valor":"1.234,56","contaContabil":{"id":0},"meioPagamento":17,"observacoes":"first"},{"id":%d,"numero":2,"dias":60,"dataVencimento":"2027-01-31","valor":"2.345,67","contaContabil":{"id":4},"meioPagamento":15,"observacoes":"second"}]`, base+1, base+2)
	}
	return fmt.Sprintf(`{"id":%d,"numero":"PO-%d","data":"2026-11-30","situacao":%s,"desconto":%q,
 "frete":"10.00","totalProdutos":"100.50","totalPedidoCompra":"110.00","dataPrevista":"2026-12-15",
 "contato":{"id":7,"nome":%q},"categoria":{"id":5,"descricao":"Category"},"notaFiscal":%s,
 "fretePorConta":"R","observacoes":"supplier note","observacoesInternas":"internal note",
 "itens":[{"produto":{"id":11,"sku":%q,"descricao":"Product"},"gtin":"GTIN-11","quantidade":"2,50","preco":"10,25","ipi":"0,50"}],
 "formaPagamento":null%s}`,
		id, id, status, discount, "Supplier "+account, invoice, sku, extra)
}

func recordPurchaseOrderDetail(t *testing.T, pool *pgxpool.Pool, account string, id int64, body string) {
	t.Helper()
	revision, err := replica.ReserveRevision(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := replicasync.NewReadThrough(pool).Record(t.Context(), account, replica.GetPurchaseOrder, id, revision, nil, []byte(body)); err != nil {
		t.Fatal(err)
	}
}

func waitPurchaseSync(t *testing.T, pool *pgxpool.Pool, kind, account string, after time.Time) time.Time {
	t.Helper()
	deadline, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	for deadline.Err() == nil {
		var latest time.Time
		err := pool.QueryRow(deadline, `SELECT c.last_sync FROM replica_coverage c JOIN jobs j ON j.account_id=c.account_id
 WHERE c.account_id=$1 AND c.resource='purchase_orders' AND c.initial_load_done AND c.last_error IS NULL
 AND c.last_sync > $2 AND j.kind=$3 AND j.next_run_at > statement_timestamp() + interval '1 minute'`,
			account, after, kind).Scan(&latest)
		if err == nil {
			return latest
		}
		time.Sleep(10 * time.Millisecond)
	}
	var lastError string
	var checkpoint []byte
	_ = pool.QueryRow(t.Context(), `SELECT c.last_error,j.checkpoint FROM replica_coverage c JOIN jobs j ON j.account_id=c.account_id
 WHERE c.account_id=$1 AND c.resource='purchase_orders' AND j.kind=$2`, account, kind).Scan(&lastError, &checkpoint)
	t.Fatalf("no completed purchase order sync for %s after %v: %s; checkpoint %s", account, after, lastError, checkpoint)
	return time.Time{}
}

func advancePurchaseSync(t *testing.T, pool *pgxpool.Pool, kind, account string, after time.Time) time.Time {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `UPDATE jobs SET next_run_at=statement_timestamp(),checkpoint=checkpoint - 'LastFull'
 WHERE kind=$1 AND account_id=$2`, kind, account); err != nil {
		t.Fatal(err)
	}
	return waitPurchaseSync(t, pool, kind, account, after)
}
