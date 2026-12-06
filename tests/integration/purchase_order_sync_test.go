//go:build integration

package integration

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestPurchaseOrderInstallmentsByPosition(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	store := storeDetail(t, replica.PurchaseOrders.Name)
	write := func(body string) int64 {
		t.Helper()
		return observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return store(ctx, tx, firstReplicaAccount, 1, revision, []byte(body))
		})
	}
	assertRows := func(wantOrdinals []int32, wantIDs []int64) {
		t.Helper()
		var ordinals []int32
		var ids []int64
		if err := pool.QueryRow(ctx, `SELECT array_agg(i.ordinal ORDER BY i.ordinal),
 array_agg(COALESCE(i.olist_id,0) ORDER BY i.ordinal)
 FROM replica.purchase_order_installments i JOIN replica.purchase_orders p
 ON (i.account_id,i.purchase_order_id)=(p.account_id,p.id)
 WHERE p.account_id=$1 AND p.olist_id=1 AND i.deleted_at IS NULL`, firstReplicaAccount).Scan(&ordinals, &ids); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(ordinals, wantOrdinals) || !slices.Equal(ids, wantIDs) {
			t.Fatalf("live installments have ordinals %v and IDs %v, want %v and %v", ordinals, ids, wantOrdinals, wantIDs)
		}
	}
	observation := func(wantRevision int64) time.Time {
		t.Helper()
		var checked time.Time
		var revision int64
		if err := pool.QueryRow(ctx, `SELECT installments_checked_at,installments_revision
 FROM replica.purchase_orders WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount).Scan(&checked, &revision); err != nil {
			t.Fatal(err)
		}
		if checked.IsZero() || revision != wantRevision {
			t.Fatalf("installment observation = %v, revision %d, want revision %d", checked, revision, wantRevision)
		}
		return checked
	}

	write(`{"id":1,"parcelas":[{}, {"id":null}, {"id":0}, {"id":"0"}, {"id":""}]}`)
	assertRows([]int32{0, 1, 2, 3, 4}, []int64{0, 0, 0, 0, 0})
	write(`{"id":1,"parcelas":[{"id":101}, {"id":"102"}]}`)
	assertRows([]int32{0, 1}, []int64{101, 102})

	stale := reserve(t, pool)
	reordered := write(`{"id":1,"parcelas":[{"id":"102"}, {"id":101}]}`)
	assertRows([]int32{0, 1}, []int64{102, 101})
	checked := observation(reordered)
	write(`{"id":1}`)
	write(`{"id":1,"parcelas":null}`)
	inTx(t, pool, func(ctx context.Context, tx pgx.Tx) error {
		return store(ctx, tx, firstReplicaAccount, 1, stale, []byte(`{"id":1,"parcelas":[]}`))
	})
	assertRows([]int32{0, 1}, []int64{102, 101})
	if got := observation(reordered); !got.Equal(checked) {
		t.Errorf("installments_checked_at changed from %v to %v without a current array", checked, got)
	}

	recordPurchaseOrderDetail(t, pool, firstReplicaAccount, 2, `{"id":2,"parcelas":[{"id":101}]}`)
	shrunk := write(`{"id":1,"parcelas":[{"id":101}]}`)
	assertRows([]int32{0}, []int64{101})
	observation(shrunk)
	var retired bool
	if err := pool.QueryRow(ctx, `SELECT i.deleted_at IS NOT NULL AND i.missed_scans=1 AND i.revision=$2
 FROM replica.purchase_order_installments i JOIN replica.purchase_orders p
 ON (i.account_id,i.purchase_order_id)=(p.account_id,p.id)
 WHERE p.account_id=$1 AND p.olist_id=1 AND i.ordinal=1`, firstReplicaAccount, shrunk).Scan(&retired); err != nil || !retired {
		t.Fatalf("ordinal 1 retired = %t: %v", retired, err)
	}
	cleared := write(`{"id":1,"parcelas":[]}`)
	assertRows(nil, nil)
	observation(cleared)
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
