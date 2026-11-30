//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestPriceListSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	for _, name := range []string{"price_lists", "price_list_exceptions", "order_installments"} {
		spec, ok := replica.ResourceByName(name)
		if !ok {
			t.Fatalf("missing registry entry for %s", name)
		}
		for _, relation := range spec.Relations {
			targets := map[string]string{"price_lists": "name", "products": "price", "orders": "order_number", "receiving_methods": "name", "payment_methods": "type"}
			fields := map[string]string{}
			for target, column := range targets {
				if relation.Target.Name == target {
					fields[column] = map[string]string{"name": "text", "price": "numeric", "order_number": "bigint", "type": "text"}[column]
				}
			}
			if len(fields) == 0 {
				continue
			}
			if err := replica.CheckRelations(ctx, pool, []replica.Relation{{
				SourceTable: name, SourceColumn: relation.Column,
				TargetTable: relation.Target.Name, TargetFields: fields,
			}}); err != nil {
				t.Fatal(err)
			}
		}
	}

	queue := jobs.NewQueue(pool)
	var missing atomic.Bool
	var details atomic.Int64
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/listas-precos":
			query, err := url.ParseQuery(req.RawQuery)
			if err != nil || query.Get("limit") != "100" || query.Get("offset") != "0" {
				return nil, fmt.Errorf("unexpected price list query %q", req.RawQuery)
			}
			if account == firstReplicaAccount && missing.Load() {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
			} else {
				name := "First"
				if account == secondReplicaAccount {
					name = "Second"
				}
				body = fmt.Sprintf(`{"itens":[{"id":9,"descricao":"Standard %s","acrescimoDesconto":"10,50"}],"paginacao":{"limit":100,"offset":0,"total":1}}`, name)
			}
		case "/listas-precos/9":
			details.Add(1)
			body = `{"id":9,"descricao":"Standard","acrescimoDesconto":10.5,"excecoes":[{"idProduto":22,"codigo":"C-1","preco":"99,90","precoPromocional":89.9}]}`
		case "/produtos/22":
			body = `{"id":22,"descricao":"Product","sku":"SKU-22","situacao":"A","tipo":"P"}`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: 200, Body: []byte(body)}, nil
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
	kind := replicasync.JobKind(replica.SyncedResource("price_lists"))
	run := func(account string, after time.Time) time.Time {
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
			if err := pool.QueryRow(deadline, `SELECT last_sync FROM replica_coverage
 WHERE account_id=$1 AND resource='price_lists' AND initial_load_done AND last_sync>$2`, account, after).Scan(&finished); err == nil {
				waitDetailDrained(t, ctx, pool, account, replica.SyncedResource("price_lists"))
				return finished
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state string
		var checkpoint []byte
		_ = pool.QueryRow(ctx, `SELECT state,checkpoint FROM jobs WHERE id=$1`, id).Scan(&state, &checkpoint)
		t.Fatalf("price list sync did not finish: state %s, checkpoint %s", state, checkpoint)
		return time.Time{}
	}
	first := run(firstReplicaAccount, time.Time{})
	run(secondReplicaAccount, time.Time{})
	if details.Load() != 2 {
		t.Fatalf("price list detail calls = %d, want 2", details.Load())
	}
	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		var row string
		err := pool.QueryRow(ctx, `SELECT p.description||','||p.markup_discount_percentage::text||','||
 e.code||','||e.price::text||','||e.promotional_price::text||','||pr.olist_id::text
 FROM replica.price_lists p
 JOIN replica.price_list_exceptions e ON e.price_list_id=p.id AND e.account_id=p.account_id
 JOIN replica.products pr ON pr.id=e.product_id AND pr.account_id=p.account_id
 WHERE p.account_id=$1 AND p.olist_id=9 AND e.deleted_at IS NULL`, account).Scan(&row)
		if err != nil || row != "Standard,10.5,C-1,99.90,89.9,22" {
			t.Fatalf("price list fields for %s: %q err=%v", account, row, err)
		}
	}
	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM replica.price_lists WHERE deleted_at IS NULL`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("reader price lists = %d err=%v", count, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}

	missing.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		first = run(firstReplicaAccount, first)
		var missed int
		var deleted, otherDeleted bool
		var children int
		err := pool.QueryRow(ctx, `SELECT p.missed_scans, p.deleted_at IS NOT NULL, o.deleted_at IS NOT NULL,
 (SELECT count(*) FROM replica.price_list_exceptions e WHERE e.price_list_id=p.id AND e.deleted_at IS NOT NULL)
 FROM replica.price_lists p
 JOIN replica.price_lists o ON o.olist_id=p.olist_id AND o.account_id=$2
 WHERE p.account_id=$1 AND p.olist_id=9`, firstReplicaAccount, secondReplicaAccount).Scan(&missed, &deleted, &otherDeleted, &children)
		if err != nil || missed != sweep || deleted != (sweep == 2) || otherDeleted || children != (sweep-1)*1 {
			t.Fatalf("sweep %d: missed=%d deleted=%t other=%t children=%d err=%v", sweep, missed, deleted, otherDeleted, children, err)
		}
	}
	var other int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.price_list_exceptions WHERE account_id=$1 AND deleted_at IS NULL`, secondReplicaAccount).Scan(&other); err != nil || other != 1 {
		t.Fatalf("other account live exceptions=%d err=%v", other, err)
	}
}

func TestOrderInstallmentSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		var body string
		switch req.Path {
		case "/pedidos":
			query, err := url.ParseQuery(req.RawQuery)
			if err != nil || query.Get("limit") != "100" {
				return nil, fmt.Errorf("unexpected order query %q", req.RawQuery)
			}
			body = `{"itens":[{"id":42,"numeroPedido":11,"situacao":3,"cliente":{"id":7,"nome":"Customer"},"valor":12.5}],"paginacao":{"limit":100,"offset":0,"total":1}}`
		case "/pedidos/42":
			body = `{"id":42,"numeroPedido":11,"situacao":3,"cliente":{"id":7,"nome":"Customer"},"itens":[{"produto":{"id":3,"sku":"sku"},"quantidade":2,"valorUnitario":10.5}],"pagamento":{"formaRecebimento":{"id":74,"nome":"Receiving"},"meioPagamento":{"id":75},"categoria":{"id":5,"nome":"Category"},"condicaoPagamento":"30 days","parcelas":[{"dias":7,"data":"2026-12-05","valor":"12,375","observacoes":"First","formaRecebimento":{"id":74,"nome":"Receiving"},"meioPagamento":{"id":75},"transacao":{"idExterno":"EXT-1","idPagamentoExterno":"PAY-1"}}]}}`
		case "/contatos/7":
			body = `{"id":7,"nome":"Customer","codigo":"C-7","cpfCnpj":"000","situacao":"A","tipoPessoa":"F","email":"customer@example.test","telefone":"000"}`
		case "/produtos/3":
			body = `{"id":3,"descricao":"Product","sku":"sku","situacao":"A","tipo":"P"}`
		case "/formas-recebimento/74":
			body = `{"id":74,"nome":"Receiving","situacao":"A"}`
		case "/categorias-receita-despesa/5":
			body = `{"id":5,"nome":"Category"}`
		default:
			if strings.HasPrefix(req.Path, "/meios-recebimento/") || req.Path == "/meios-recebimento/75" {
				body = `{"id":75,"nome":"Method"}`
			} else {
				return nil, fmt.Errorf("unexpected path %q", req.Path)
			}
		}
		return &olist.Response{Status: 200, Body: []byte(body)}, nil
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
	kind := replicasync.JobKind(replica.Orders)
	id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind})
	if err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for deadline.Err() == nil {
		var done bool
		if err := pool.QueryRow(deadline, `SELECT initial_load_done FROM replica_coverage WHERE account_id=$1 AND resource='orders'`, firstReplicaAccount).Scan(&done); err == nil && done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = id
	var row string
	err = pool.QueryRow(ctx, `SELECT i.days::text||','||i.date::text||','||i.amount::text||','||i.notes||','||
 r.olist_id::text||','||m.olist_id::text||','||i.external_id||','||i.external_payment_id
 FROM replica.orders o JOIN replica.order_installments i ON i.order_id=o.id
 JOIN replica.receiving_methods r ON r.id=i.receiving_method_id
 JOIN replica.payment_methods m ON m.id=i.payment_method_id
 WHERE o.account_id=$1 AND o.olist_id=42 AND i.deleted_at IS NULL`, firstReplicaAccount).Scan(&row)
	if err != nil || row != "7,2026-12-05,12.375,First,74,75,EXT-1,PAY-1" {
		t.Fatalf("order installments: %q err=%v", row, err)
	}
	if err := replica.CheckRelations(ctx, pool, []replica.Relation{{
		SourceTable: "order_installments", SourceColumn: "order_id",
		TargetTable: "orders", TargetFields: map[string]string{"order_number": "bigint"},
	}}); err != nil {
		t.Fatal(err)
	}
	var items int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.order_items oi JOIN replica.orders o ON o.id=oi.order_id
 WHERE o.account_id=$1 AND o.olist_id=42`, firstReplicaAccount).Scan(&items); err != nil || items != 1 {
		t.Fatalf("order items = %d err=%v", items, err)
	}
}

// A second detail with fewer installments replaces the collection: the
// dropped row counts one miss, and the next detail without it tombstones it.
func TestOrderInstallmentReplacement(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	account := firstReplicaAccount
	store := func(revision int64, parcelas string) error {
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return replica.StoreOrderDetail(ctx, tx, account, 42, revision, []byte(
				`{"id":42,"numeroPedido":11,"situacao":3,"cliente":{"id":7},"pagamento":{"parcelas":`+parcelas+`}}`))
		})
	}
	two := `[{"dias":7,"valor":1.5,"formaRecebimento":{"id":74},"meioPagamento":{"id":75}},{"dias":14,"valor":2.5,"formaRecebimento":{"id":74},"meioPagamento":{"id":75}}]`
	one := `[{"dias":7,"valor":1.5,"formaRecebimento":{"id":74},"meioPagamento":{"id":75}}]`
	rev := func() int64 {
		t.Helper()
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	if err := store(rev(), two); err != nil {
		t.Fatal(err)
	}
	if err := store(rev(), one); err != nil {
		t.Fatal(err)
	}
	var live, missed int
	var deleted bool
	err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE i.deleted_at IS NULL), COALESCE(sum(i.missed_scans),0),
 bool_or(i.deleted_at IS NOT NULL) FROM replica.order_installments i JOIN replica.orders o ON o.id=i.order_id
 WHERE o.account_id=$1 AND o.olist_id=42`, account).Scan(&live, &missed, &deleted)
	if err != nil || live != 2 || missed != 1 || deleted {
		t.Fatalf("after replacement: live=%d missed=%d deleted=%t err=%v", live, missed, deleted, err)
	}
	if err := store(rev(), one); err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE i.deleted_at IS NULL),
 bool_or(i.deleted_at IS NOT NULL) FROM replica.order_installments i JOIN replica.orders o ON o.id=i.order_id
 WHERE o.account_id=$1 AND o.olist_id=42`, account).Scan(&live, &deleted)
	if err != nil || live != 1 || !deleted {
		t.Fatalf("after two scans without it: live=%d deleted=%t err=%v", live, deleted, err)
	}
	// A negative reference is rejected and rolls the observation back.
	if err := store(rev(), `[{"dias":7,"formaRecebimento":{"id":-1}}]`); err == nil {
		t.Fatal("accepted a negative installment reference")
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.order_installments i JOIN replica.orders o ON o.id=i.order_id
 WHERE o.account_id=$1 AND o.olist_id=42 AND i.deleted_at IS NULL`, account).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("live installments after rejected write = %d err=%v", kept, err)
	}
}

// A second price-list detail with fewer exceptions replaces the collection
// with the same two-scan tombstone. The embedded nome form fills the name.
func TestPriceListExceptionReplacement(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	account := firstReplicaAccount
	spec, ok := replica.ResourceByName("price_lists")
	if !ok || spec.Detail.Store == nil {
		t.Fatal("price lists have no detail store")
	}
	store := func(revision int64, body string) error {
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return spec.Detail.Store(ctx, tx, account, 9, revision, []byte(body))
		})
	}
	rev := func() int64 {
		t.Helper()
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	// The embedded form (order detail, ListaPrecoResponseModel) carries nome.
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := replica.StoreRecord(ctx, tx, account, "price_lists", rev(), []byte(`{"id":9,"nome":"Embedded list"}`), false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var name string
	if err := pool.QueryRow(ctx, `SELECT name FROM replica.price_lists WHERE account_id=$1 AND olist_id=9`, account).Scan(&name); err != nil || name != "Embedded list" {
		t.Fatalf("embedded price list name = %q err=%v", name, err)
	}
	two := `{"id":9,"descricao":"Standard","excecoes":[{"idProduto":22,"codigo":"C-1"},{"idProduto":23,"codigo":"C-2"}]}`
	one := `{"id":9,"descricao":"Standard","excecoes":[{"idProduto":22,"codigo":"C-1"}]}`
	if err := store(rev(), two); err != nil {
		t.Fatal(err)
	}
	if err := store(rev(), one); err != nil {
		t.Fatal(err)
	}
	var live, missed int
	var deleted bool
	err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE e.deleted_at IS NULL), COALESCE(sum(e.missed_scans),0),
 bool_or(e.deleted_at IS NOT NULL) FROM replica.price_list_exceptions e JOIN replica.price_lists p ON p.id=e.price_list_id
 WHERE p.account_id=$1 AND p.olist_id=9`, account).Scan(&live, &missed, &deleted)
	if err != nil || live != 2 || missed != 1 || deleted {
		t.Fatalf("after replacement: live=%d missed=%d deleted=%t err=%v", live, missed, deleted, err)
	}
	if err := store(rev(), one); err != nil {
		t.Fatal(err)
	}
	err = pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE e.deleted_at IS NULL),
 bool_or(e.deleted_at IS NOT NULL) FROM replica.price_list_exceptions e JOIN replica.price_lists p ON p.id=e.price_list_id
 WHERE p.account_id=$1 AND p.olist_id=9`, account).Scan(&live, &deleted)
	if err != nil || live != 1 || !deleted {
		t.Fatalf("after two scans without it: live=%d deleted=%t err=%v", live, deleted, err)
	}
}
