//go:build integration

package integration

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestOrderItemObservations(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	first, second := firstReplicaAccount, secondReplicaAccount
	const id = 42
	reserve := func() int64 {
		t.Helper()
		revision, err := replica.ReserveOrderRevision(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return revision
	}
	store := func(account string, revision int64, body string) error {
		return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return replica.StoreOrderDetail(ctx, tx, account, id, revision, []byte(body))
		})
	}
	detail := func(account, body string) int64 {
		t.Helper()
		revision := reserve()
		if err := store(account, revision, body); err != nil {
			t.Fatal(err)
		}
		return revision
	}
	list := func(revision int64, body string) {
		t.Helper()
		page := replica.OrderPage{Items: []json.RawMessage{json.RawMessage(body)}}
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return replica.StoreOrderPage(ctx, tx, first, page, revision, 0, false)
		}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(account string, revision int64, pending bool, totals ...string) {
		t.Helper()
		tx, err := replica.BeginRead(ctx, pool, []string{account})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		var gotRevision int64
		var checked, gotPending bool
		var gotTotals []string
		err = tx.QueryRow(ctx, `SELECT COALESCE(o.items_revision,0), o.items_checked_at IS NOT NULL, o.detail_pending,
 ARRAY(SELECT COALESCE(i.line_total::text,'null') FROM replica.order_items i WHERE i.order_id=o.id ORDER BY i.ordinal)
 FROM replica.orders o WHERE o.olist_id=$1`, id).Scan(&gotRevision, &checked, &gotPending, &gotTotals)
		if err != nil || gotRevision != revision || checked != (revision != 0) || gotPending != pending || !slices.Equal(gotTotals, totals) {
			t.Fatalf("account %s: items revision %d, checked %t, pending %t, totals %v: %v", account, gotRevision, checked, gotPending, gotTotals, err)
		}
	}

	const summary = `{"id":42,"numeroPedido":11,"situacao":3}`
	const changed = `{"id":42,"numeroPedido":11,"situacao":4}`
	const empty = `{"id":42,"numeroPedido":11,"situacao":3,"itens":[]}`
	list(reserve(), summary)
	detail(first, summary)
	check(first, 0, false)
	secondRevision := detail(second, `{"id":42,"numeroPedido":11,"itens":[{"produto":{"id":3},"quantidade":2,"valorUnitario":3}]}`)
	stale := reserve()
	firstRevision := detail(first, `{"id":42,"numeroPedido":11,"situacao":3,"itens":[{"produto":{"id":3},"quantidade":1.234,"valorUnitario":5.678},{"quantidade":1},{"valorUnitario":2}]}`)
	check(first, firstRevision, false, "7.006652", "null", "null")
	check(second, secondRevision, false, "6")

	detail(first, summary)
	detail(first, `{"id":42,"numeroPedido":11,"situacao":3,"itens":null}`)
	list(reserve(), summary)
	list(stale, changed)
	check(first, firstRevision, false, "7.006652", "null", "null")
	if err := store(first, reserve(), `{"id":42,"numeroPedido":11,"situacao":3,"itens":[{"quantidade":2,"valorUnitario":2},null]}`); err == nil {
		t.Fatal("accepted a malformed item")
	}
	check(first, firstRevision, false, "7.006652", "null", "null")

	list(reserve(), changed)
	check(first, 0, true, "7.006652", "null", "null")
	if err := store(first, stale, empty); err != nil {
		t.Fatal(err)
	}
	check(first, 0, true, "7.006652", "null", "null")
	replacement := detail(first, `{"id":42,"numeroPedido":11,"situacao":4,"itens":[{"quantidade":11,"valorUnitario":2}]}`)
	check(first, replacement, false, "22")
	detail(first, summary)
	check(first, 0, false, "22")
	emptyRevision := detail(first, empty)
	check(first, emptyRevision, false)
	writeRevision := reserve()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return replica.ConfirmOrderWrite(ctx, tx, first, id, writeRevision)
	}); err != nil {
		t.Fatal(err)
	}
	check(first, 0, true)
	check(second, secondRevision, false, "6")
}

func TestOrderItemObservationMigration(t *testing.T) {
	ctx := t.Context()
	pool := replicaDatabaseBefore(t, "054_order_item_observations.sql")
	if _, err := pool.Exec(ctx, `INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`, firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.orders (account_id,olist_id,raw,detail,detail_checked_at,revision,detail_pending,deleted_at)
 SELECT account, id, '{}', detail::jsonb, now(), id+100, pending, CASE WHEN deleted THEN now() END
 FROM (VALUES ($1::uuid,1,'{"itens":[{}]}',false,false),($1,2,'{"itens":[]}',false,false),
  ($1,3,'{}',false,false),($1,4,'{"itens":null}',false,false),($1,5,NULL,false,false),
  ($1,6,'{"itens":[]}',true,false),($1,7,'{"itens":[]}',false,true),($2,1,'{}',false,false)) v(account,id,detail,pending,deleted)`,
		firstReplicaAccount, secondReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO replica.order_items (account_id,order_id,ordinal,raw,revision,quantity,unit_price)
 SELECT account_id,id,0,'{}',revision,2.125,3.125 FROM replica.orders WHERE account_id=$1 AND olist_id=1`, firstReplicaAccount); err != nil {
		t.Fatal(err)
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	for _, want := range []struct {
		account                     string
		id, revision                int64
		detailPending, itemsPending bool
	}{
		{firstReplicaAccount, 1, 101, false, false}, {firstReplicaAccount, 2, 102, false, false},
		{firstReplicaAccount, 3, 0, false, true}, {firstReplicaAccount, 4, 0, false, true}, {firstReplicaAccount, 5, 0, false, true},
		{firstReplicaAccount, 6, 0, true, true}, {firstReplicaAccount, 7, 0, false, false}, {secondReplicaAccount, 1, 0, false, true},
	} {
		var revision int64
		var detailPending, itemsPending, checked bool
		err := pool.QueryRow(ctx, `SELECT COALESCE(items_revision,0), detail_pending, items_pending, COALESCE(items_checked_at=detail_checked_at,false)
 FROM replica.orders WHERE account_id=$1 AND olist_id=$2`, want.account, want.id).Scan(&revision, &detailPending, &itemsPending, &checked)
		if err != nil || revision != want.revision || detailPending != want.detailPending || itemsPending != want.itemsPending || checked != (want.revision != 0) {
			t.Errorf("account %s order %d: items revision %d, checked %t, detail pending %t, items pending %t: %v", want.account, want.id, revision, checked, detailPending, itemsPending, err)
		}
	}
	spec, ok := replica.ResourceByName(replica.Orders.Name)
	if !ok {
		t.Fatal("orders are missing from the registry")
	}
	query, args := replicasync.PendingDetailQuery(spec, secondReplicaAccount, false, time.Time{})
	var id int64
	var listRevision *int64
	if err := pool.QueryRow(ctx, query, args...).Scan(&id, &listRevision); err != nil || id != 1 {
		t.Fatalf("legacy order was not queued: %d, %v", id, err)
	}
	revision, err := replica.ReserveOrderRevision(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	// The migration fixture uses legacy revisions. The next accepted observation
	// can omit the array and still drain the one-time backfill work.
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return replica.StoreOrderDetail(ctx, tx, secondReplicaAccount, id, revision+200, []byte(`{"id":1,"numeroPedido":11}`))
	}); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, query, args...).Scan(&id, &listRevision); err != pgx.ErrNoRows {
		t.Fatalf("order stayed queued after a fresh detail: %v", err)
	}
	var total string
	if err := pool.QueryRow(ctx, `SELECT line_total::text FROM replica.order_items`).Scan(&total); err != nil || total != "6.640625" {
		t.Fatalf("legacy line total %q: %v", total, err)
	}
}
