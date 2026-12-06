//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

// TestStockMovementWindowRetirement checks the two bounds of one observation: the
// request reaches Margin days past the window to fetch, and only a date inside
// the window (bounds included) can be retired, because the margin makes a window
// bound fully inside the request. A day that only the margin reaches is never
// retired. A day inside the window takes a miss per observation and retires after
// two, while a movement that is still there never retires. The window's own first
// day takes one miss on the first day and keeps it, because the next window
// starts one day later and that day has left the window.
func TestStockMovementWindowRetirement(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	account := firstReplicaAccount
	insertStockItem(t, pool, account, 800)
	spec, ok := replica.ResourceByName(replica.StockMovementLogs.Name)
	if !ok || spec.Detail.Window == nil || spec.Detail.Window.Store == nil {
		t.Fatal("the movement window is not registered")
	}
	window := *spec.Detail.Window
	if window.Margin < 2 {
		t.Fatalf("the window margin is %d days", window.Margin)
	}
	today := time.Date(2026, time.December, 6, 12, 0, 0, 0, time.UTC)
	day := func(offset int) time.Time { return today.AddDate(0, 0, offset) }
	addDays := func(date string, days int) string {
		t.Helper()
		parsed := must1(time.Parse(time.DateOnly, date))(t)
		return parsed.AddDate(0, 0, days).Format(time.DateOnly)
	}
	requestFrom, _ := window.Request(day(0), true)
	windowFrom, _ := window.Range(day(0), true)
	// The day the request reaches but the window does not, the window's own first
	// day, a day one inside it, and a day two inside it.
	marginOnly := addDays(requestFrom, 1)
	windowEdge := windowFrom
	oneInside := addDays(windowFrom, 1)
	twoInside := addDays(windowFrom, 2)
	if marginOnly == windowEdge || windowEdge == oneInside || oneInside == twoInside {
		t.Fatalf("the test days are not distinct: %s %s %s %s", marginOnly, windowEdge, oneInside, twoInside)
	}
	movement := func(id int64, date string) string {
		return fmt.Sprintf(`{"id":%d,"idProduto":800,"idDeposito":9,"tipo":"E","quantidade":1,"data":"%s 09:00:00"}`, id, date)
	}
	page := func(bodies ...string) []byte {
		return []byte(fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":%d,"offset":0,"total":%d}}`,
			strings.Join(bodies, ","), len(bodies), len(bodies)))
	}
	var revision int64 = 1
	apply := func(now time.Time, bodies ...string) {
		t.Helper()
		from, to := window.Request(now, true)
		retireFrom, retireTo := window.Range(now, true)
		revision++
		bounds := replica.WindowRange{From: from, To: to, RetireFrom: retireFrom, RetireTo: retireTo}
		must(t, pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return window.Store(ctx, tx, account, 800, 0, revision, bounds, page(bodies...))
		}))
	}
	state := func(id int64) (missed int, deleted bool) {
		t.Helper()
		must(t, pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.stock_movement_logs
 WHERE account_id=$1 AND olist_id=$2`, account, id).Scan(&missed, &deleted))
		return missed, deleted
	}
	present := day(-1).Format(time.DateOnly)
	apply(day(0), movement(61, present), movement(81, twoInside), movement(82, marginOnly), movement(83, windowEdge), movement(84, oneInside))
	for _, id := range []int64{61, 81, 82, 83, 84} {
		if missed, deleted := state(id); missed != 0 || deleted {
			t.Fatalf("movement %d starts at missed %d, deleted %t", id, missed, deleted)
		}
	}
	// Day N: the window is unchanged, so every day inside it counts a miss,
	// including its own first day. The margin day counts none.
	apply(day(0), movement(61, present))
	for _, want := range []struct {
		id   int64
		miss int
	}{{81, 1}, {82, 0}, {83, 1}, {84, 1}, {61, 0}} {
		if missed, deleted := state(want.id); missed != want.miss || deleted {
			t.Fatalf("day N, movement %d: missed %d, deleted %t, want missed %d", want.id, missed, deleted, want.miss)
		}
	}
	// Day N+1: the window starts one day later. The two-inside day and the
	// one-inside day are still inside it, take their second miss and retire. The
	// window's own first day of day N has left the window and keeps its one miss.
	apply(day(1), movement(61, present))
	for _, id := range []int64{81, 84} {
		if missed, deleted := state(id); missed != 2 || !deleted {
			t.Fatalf("the day %d after two misses: missed %d, deleted %t", id, missed, deleted)
		}
	}
	if missed, deleted := state(83); missed != 1 || deleted {
		t.Fatalf("the window's first day of the day before: missed %d, deleted %t, want one miss and no tombstone", missed, deleted)
	}
	for _, id := range []int64{82, 61} {
		if missed, deleted := state(id); missed != 0 || deleted {
			t.Fatalf("movement %d: missed %d, deleted %t", id, missed, deleted)
		}
	}
}

// A detail names the whole embedded collection, so an omitted row is deleted at
// once. A list item does not, so a row needs two observations without it.
func TestEmbeddedCollectionDeletionFollowsItsSource(t *testing.T) {
	pool := newOrderReplicaPool(t)
	invoices, ok := replica.ResourceByName("invoices")
	if !ok || invoices.StorePage == nil {
		t.Fatal("invoices have no list store")
	}
	const both, one = `{"id":1,"marcadores":[{"descricao":"A"},{"descricao":"B"}]}`, `{"id":1,"marcadores":[{"descricao":"A"}]}`
	detail := func(body string) {
		t.Helper()
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return invoices.Detail.Store(ctx, tx, firstReplicaAccount, 1, revision, []byte(body))
		})
	}
	list := func() {
		t.Helper()
		observe(t, pool, func(ctx context.Context, tx pgx.Tx, revision int64) error {
			return invoices.StorePage(ctx, tx, firstReplicaAccount, replica.ListPage{Items: []json.RawMessage{json.RawMessage(one)}}, revision, 0, false)
		})
	}
	assertSecond := func(step string, missed int, deleted bool) {
		t.Helper()
		var gotMissed int
		var gotDeleted bool
		must(t, pool.QueryRow(t.Context(), `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.invoice_markers
 WHERE account_id=$1 AND ordinal=1`, firstReplicaAccount).Scan(&gotMissed, &gotDeleted))
		if gotMissed != missed || gotDeleted != deleted {
			t.Fatalf("%s: missed %d, deleted %t, want %d, %t", step, gotMissed, gotDeleted, missed, deleted)
		}
	}
	detail(both)
	list()
	assertSecond("first list without the row", 1, false)
	list()
	assertSecond("second list without the row", 2, true)
	detail(both)
	assertSecond("restored", 0, false)
	detail(one)
	assertSecond("detail without the row", 1, true)
}

func insertStockItem(t *testing.T, pool *pgxpool.Pool, account string, id int64) {
	t.Helper()
	execSQL(t, pool, `WITH product AS (
 INSERT INTO replica.products (account_id,olist_id,revision) VALUES ($1,$2,1) RETURNING id)
 INSERT INTO replica.stock_items (account_id,olist_id,product_id,revision) SELECT $1,$2,id,1 FROM product`,
		account, id)
}
