//go:build integration

package integration

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestOrderSweepReconciliation(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	account := firstReplicaAccount
	read := query.NewOrders(pool)
	reserve := func() int64 {
		t.Helper()
		revision, err := replica.ReserveRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	complete := func(revision int64, count int64, missing ...int64) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			got, err := replica.Orders.PublishSweep(ctx, tx, account, revision, missing, nil)
			if err == nil && got != count {
				t.Fatalf("sweep count = %d, want %d", got, count)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	start := func() int64 {
		t.Helper()
		revision := reserve()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			_, err := replica.Orders.StartSweep(ctx, tx, account, revision, true)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return revision
	}
	page, err := replica.DecodeOrderPage([]byte(`{"itens":[{"id":42,"numeroPedido":11}],"paginacao":{"limit":1,"offset":0,"total":2}}`), 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	first := start()
	store := func(scan int64, p replica.ListPage) error {
		revision := reserve()
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return replica.StoreOrderPage(ctx, tx, account, p, revision, scan, false) })
	}
	if err := store(first, page); err != nil {
		t.Fatal(err)
	}
	duplicate := page
	duplicate.Page.Offset = 1
	if err := store(first, duplicate); err != nil {
		t.Fatalf("duplicate page: %v", err)
	}
	if got, err := read.Read(ctx, account, replica.ListOrders, 0, nil); got != nil || err != nil {
		t.Fatalf("partial sweep became readable: %s, %v", got, err)
	}

	second := start()
	if err := store(second, page); err != nil {
		t.Fatal(err)
	}
	other, err := replica.DecodeOrderPage([]byte(`{"itens":[{"id":43,"numeroPedido":12}],"paginacao":{"limit":1,"offset":1,"total":2}}`), 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := store(second, other); err != nil {
		t.Fatal(err)
	}
	complete(second, 2)
	detail := []byte(`{"id":42,"numeroPedido":11,"itens":[]}`)
	saveDetail := func(revision int64) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return replica.StoreOrderDetail(ctx, tx, account, 42, revision, detail) }); err != nil {
			t.Fatal(err)
		}
	}
	saveDetail(reserve())
	stale := reserve()
	assertDeletion := func(missed int, deleted bool) {
		t.Helper()
		var actualMissed int
		var actualDeleted, checked, observed bool
		if err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL,items_checked_at IS NOT NULL,items_revision IS NOT NULL
 FROM replica.orders WHERE account_id=$1 AND olist_id=42`, account).Scan(&actualMissed, &actualDeleted, &checked, &observed); err != nil || actualMissed != missed || actualDeleted != deleted || checked != !deleted || observed != !deleted {
			t.Fatalf("missed %d, tombstone %v, items checked %v, observed %v: %v", actualMissed, actualDeleted, checked, observed, err)
		}
	}
	partial := start()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return replica.Orders.CompleteSweep(ctx, tx, account, partial, 2) }); !errors.Is(err, replica.ErrSweepChanged) {
		t.Fatalf("partial sweep: %v", err)
	}
	assertDeletion(0, false)
	complete(start(), 0)
	assertDeletion(1, false)
	if body, err := read.Read(ctx, account, replica.GetOrder, 42, nil); body != nil || err != nil {
		t.Fatalf("missing order detail: %s, %v", body, err)
	}
	complete(start(), 0, 42)
	assertDeletion(2, true)
	saveDetail(stale)
	assertDeletion(2, true)
	if err := store(0, page); err != nil {
		t.Fatal(err)
	}
	var observed bool
	if err := pool.QueryRow(ctx, `SELECT items_revision IS NOT NULL FROM replica.orders WHERE account_id=$1 AND olist_id=42 AND deleted_at IS NULL`, account).Scan(&observed); err != nil || observed {
		t.Fatalf("restored parent has an items observation: %v, %v", observed, err)
	}
}
