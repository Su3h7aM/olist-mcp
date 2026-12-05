//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// TestStockSync covers parity group H: the stock list, the detail with its
// per-deposit balances, the movement log of the product's stock position as
// history read in date windows, the two-sweep tombstone and two accounts that
// share the upstream IDs.
func TestStockSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var slim, dropped atomic.Bool
	var edit atomic.Int32
	// depositField selects what movement 71 says about its deposit: 0 names the
	// deposit, 1 omits the field, 2 writes null and 3 writes zero.
	var depositField atomic.Int32
	// forgetMovement drops the newer recent movement, so the recent window can
	// retire a line that it did not return.
	var forgetMovement atomic.Bool
	// duplicateDeposit makes the detail carry the same deposit twice.
	var duplicateDeposit atomic.Bool
	var windowFrom, windowTo atomic.Value
	now := time.Now()
	// The two recent movements are inside every recent window. The old movement
	// is outside it, so no window reads it again after the first load.
	recentAt := now.AddDate(0, 0, -2).Format(time.DateOnly)
	olderAt := now.AddDate(0, 0, -1).Format(time.DateOnly)
	accountName := func(account string) string {
		if account == secondReplicaAccount {
			return "second"
		}
		return "first"
	}
	// movementLines returns the movement log of one product for the window that
	// the sync asked for. The route reads a date range: without one it answers
	// only the most recent records.
	movementLines := func(product string, from, to string) []string {
		if product != "800" {
			return nil
		}
		deposit := `"idDeposito":9,`
		switch depositField.Load() {
		case 1:
			deposit = ""
		case 2:
			deposit = `"idDeposito":null,`
		case 3:
			deposit = `"idDeposito":0,`
		}
		lines := []struct{ date, body string }{
			{"2021-03-04", `{"id":61,"idProduto":800,"idDeposito":9,"tipo":"E","quantidade":1,"data":"2021-03-04 10:00:00","usuario":"Ana","origem":"api"}`},
			{recentAt, fmt.Sprintf(`{"id":71,"idProduto":800,%s"tipo":"E","quantidade":3.5,"preco":10,"data":"%s 14:30:00","observacao":"First line","usuario":"Ana","origem":"ajuste_manual","origemDescricao":"Manual","idOrigem":42,"objOrigem":"pedido"}`, deposit, recentAt)},
			{olderAt, fmt.Sprintf(`{"id":72,"idProduto":800,"idDeposito":0,"tipo":"B","quantidade":-1,"data":"%s 08:00:00","usuario":"Bia","origem":"api"}`, olderAt)},
		}
		var lines2 []string
		for _, line := range lines {
			if line.date < from || line.date >= to {
				continue
			}
			if line.date == olderAt && forgetMovement.Load() {
				continue
			}
			lines2 = append(lines2, line.body)
		}
		return lines2
	}
	handlers := replicasync.Handlers(pool, func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		name := accountName(account)
		paged := func() error {
			params, _ := url.ParseQuery(req.RawQuery)
			if params.Get("limit") != "100" || params.Get("offset") != "0" {
				return fmt.Errorf("unexpected page %q", req.RawQuery)
			}
			return nil
		}
		var body string
		switch req.Path {
		case "/estoque":
			if err := paged(); err != nil {
				return nil, err
			}
			if dropped.Load() {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
				break
			}
			description := "Stock " + name
			if edit.Load() > 0 {
				// A changed list item queues the detail again.
				description = fmt.Sprintf("Stock %s edited %d", name, edit.Load())
			}
			body = fmt.Sprintf(`{"itens":[{"idProduto":800,"sku":"K-%s","nome":%q,"saldo":12.5,"reservado":2,"disponivel":10.5,"localizacao":"A1"},{"idProduto":801,"sku":"S-%s","nome":"Stock two","saldo":1,"reservado":0,"disponivel":1}],"paginacao":{"limit":100,"offset":0,"total":2}}`,
				name, description, name)
		case "/estoque/800":
			if dropped.Load() {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			balances := fmt.Sprintf(`{"id":9,"nome":"Main %s","desconsiderar":false,"saldo":12.5,"reservado":2,"disponivel":10.5,"empresa":"Company %s"}`, name, name)
			if !slim.Load() {
				balances += `,{"id":10,"nome":"Second","desconsiderar":true,"saldo":0,"reservado":0,"disponivel":0}`
			}
			if duplicateDeposit.Load() {
				// The same deposit twice, with a different balance: a malformed
				// answer must not replace the stored one.
				balances += `,{"id":9,"nome":"Main again","saldo":99,"reservado":0,"disponivel":99}`
			}
			body = fmt.Sprintf(`{"id":800,"nome":"Stock %s","codigo":"C800","unidade":"UN","saldo":12.5,"reservado":2,"disponivel":10.5,"localizacao":"A1","depositos":[%s]}`, name, balances)
		case "/estoque/801":
			if dropped.Load() {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			// The same deposit as product 800, with its own balance.
			body = fmt.Sprintf(`{"id":801,"nome":"Stock two","codigo":"C801","unidade":"KG","saldo":1,"reservado":0,"disponivel":1,"depositos":[{"id":9,"nome":"Main %s","saldo":1,"reservado":0,"disponivel":1}]}`, name)
		case "/estoque/800/logs-movimentacao", "/estoque/801/logs-movimentacao":
			if err := paged(); err != nil {
				return nil, err
			}
			params, _ := url.ParseQuery(req.RawQuery)
			from, to := params.Get("dataInicio"), params.Get("dataFim")
			if from == "" || to == "" {
				return nil, fmt.Errorf("movement log read without a window: %q", req.RawQuery)
			}
			windowFrom.Store(from)
			windowTo.Store(to)
			product := "800"
			if req.Path == "/estoque/801/logs-movimentacao" {
				product = "801"
			}
			var items string
			for i, line := range movementLines(product, from, to) {
				if i > 0 {
					items += ","
				}
				items += line
			}
			total := len(movementLines(product, from, to))
			body = fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":%d}}`, items, total)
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

	var sequence int
	run := func(account string) {
		t.Helper()
		sequence++
		// The wait is on this cycle's own completion, not on a schedule that the
		// schedule: the job finishes when the coverage records it.
		var since time.Time
		if err := pool.QueryRow(ctx, `SELECT COALESCE(list_observed_at,'epoch') FROM replica_coverage
 WHERE account_id=$1 AND resource=$2`, account, replica.StockItems.Name).Scan(&since); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		kind := replicasync.JobKind(replica.StockItems)
		id, err := queue.Enqueue(ctx, jobs.Request{
			Kind: kind, AccountID: account, IdempotencyKey: fmt.Sprintf("%s-%s-%d", kind, account, sequence),
		})
		if err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var latest time.Time
			err := pool.QueryRow(deadline, `SELECT c.list_observed_at FROM replica_coverage c JOIN jobs j ON j.id=$4
 WHERE c.account_id=$1 AND c.resource=$2 AND c.initial_load_done AND c.last_error IS NULL
  AND c.list_observed_at>$3 AND j.state='pending' AND COALESCE(j.checkpoint->>'Stage','')=''`, account, replica.StockItems.Name, since, id).Scan(&latest)
			if err == nil {
				waitDetailDrained(t, ctx, pool, account, replica.StockItems)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state, checkpoint, lastError, jobError string
		_ = pool.QueryRow(ctx, `SELECT j.state,COALESCE(j.checkpoint::text,''),COALESCE(c.last_error,''),COALESCE(j.last_error,'') FROM jobs j
 LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$2 WHERE j.id=$1`, id, replica.StockItems.Name).Scan(&state, &checkpoint, &lastError, &jobError)
		t.Fatalf("stock sync for %s did not finish: state %s, checkpoint %s, error %s, job error %s", account, state, checkpoint, lastError, jobError)
	}

	// runExpectError enqueues one cycle and waits for its recorded failure.
	runExpectError := func(account, want string) string {
		t.Helper()
		sequence++
		kind := replicasync.JobKind(replica.StockItems)
		if _, err := queue.Enqueue(ctx, jobs.Request{
			Kind: kind, AccountID: account, IdempotencyKey: fmt.Sprintf("%s-error-%s-%d", kind, account, sequence),
		}); err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 20*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var message string
			err := pool.QueryRow(deadline, `SELECT COALESCE(last_error,'') FROM replica_coverage
 WHERE account_id=$1 AND resource=$2`, account, replica.StockItems.Name).Scan(&message)
			if err == nil && message != "" {
				if !strings.Contains(message, want) {
					t.Fatalf("sync failed with %q, want %q", message, want)
				}
				return message
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("the sync of %s did not report %q", account, want)
		return ""
	}

	for _, account := range []string{firstReplicaAccount, secondReplicaAccount} {
		run(account)
		name := accountName(account)
		var sku, code, unit, location, balance, reserved, available string
		var detailLoaded, detailPending bool
		if err := pool.QueryRow(ctx, `SELECT s.list_item->>'sku',s.detail->>'codigo',s.detail->>'unidade',s.location,s.balance::text,s.reserved::text,s.available::text,
 s.detail_loaded,s.detail_pending
 FROM replica.stock_items s JOIN replica.products p ON p.account_id=s.account_id AND p.id=s.product_id
 WHERE s.account_id=$1 AND s.olist_id=800 AND p.olist_id=800`, account).Scan(&sku, &code, &unit, &location,
			&balance, &reserved, &available, &detailLoaded, &detailPending); err != nil {
			t.Fatal(err)
		}
		if sku != "K-"+name || code != "C800" || unit != "UN" || location != "A1" ||
			balance != "12.5" || reserved != "2" || available != "10.5" || !detailLoaded || detailPending {
			t.Fatalf("stock row for %s: sku %q, code %q, unit %q, location %q, balance %q, reserved %q, available %q, detail %t, pending %t",
				account, sku, code, unit, location, balance, reserved, available, detailLoaded, detailPending)
		}
		// Each product keeps its own balance of the same deposit.
		var deposits, movements int
		for _, query := range []struct {
			target *int
			sql    string
		}{
			{&deposits, `SELECT count(*) FROM replica.stock_item_deposits d
 JOIN replica.stock_items s ON s.account_id=d.account_id AND s.id=d.stock_item_id
 WHERE d.account_id=$1 AND s.olist_id=800 AND d.deleted_at IS NULL`},
			{&movements, `SELECT count(*) FROM replica.stock_movement_logs m
 JOIN replica.stock_items s ON s.account_id=m.account_id AND s.id=m.stock_item_id
 WHERE m.account_id=$1 AND s.olist_id=800 AND m.deleted_at IS NULL`},
		} {
			if err := pool.QueryRow(ctx, query.sql, account).Scan(query.target); err != nil {
				t.Fatal(err)
			}
		}
		if deposits != 2 || movements != 3 {
			t.Fatalf("stock children for %s: deposits %d, movements %d", account, deposits, movements)
		}
		var firstBalance, secondBalance string
		if err := pool.QueryRow(ctx, `SELECT
 COALESCE((SELECT d.balance::text FROM replica.stock_item_deposits d
  JOIN replica.stock_items s ON s.account_id=d.account_id AND s.id=d.stock_item_id
  WHERE d.account_id=$1 AND s.olist_id=800 AND d.olist_id=9 AND d.deleted_at IS NULL),''),
 COALESCE((SELECT d.balance::text FROM replica.stock_item_deposits d
  JOIN replica.stock_items s ON s.account_id=d.account_id AND s.id=d.stock_item_id
  WHERE d.account_id=$1 AND s.olist_id=801 AND d.olist_id=9 AND d.deleted_at IS NULL),'')`, account).Scan(&firstBalance, &secondBalance); err != nil {
			t.Fatal(err)
		}
		if firstBalance != "12.5" || secondBalance != "1" {
			t.Fatalf("deposit 9 balances for %s: product 800 %q, product 801 %q", account, firstBalance, secondBalance)
		}
		var depositCompany string
		var depositOlistID int64
		var disregard bool
		if err := pool.QueryRow(ctx, `SELECT r.company,r.disregard,r.olist_id FROM replica.stock_item_deposits d
 JOIN replica.stock_items s ON s.account_id=d.account_id AND s.id=d.stock_item_id
 JOIN replica.deposits r ON r.account_id=d.account_id AND r.id=d.deposit_id
 WHERE d.account_id=$1 AND s.olist_id=800 AND d.olist_id=9`, account).Scan(&depositCompany, &disregard, &depositOlistID); err != nil {
			t.Fatal(err)
		}
		if depositCompany != "Company "+name || disregard || depositOlistID != 9 {
			t.Fatalf("deposit for %s: company %q, disregard %t, deposit %d", account, depositCompany, disregard, depositOlistID)
		}
		var kind, user, origin, originDescription, originType string
		var quantity, price, originID string
		var movedAt time.Time
		var movedDeposit int64
		if err := pool.QueryRow(ctx, `SELECT m.type,m.quantity::text,m.price_amount::text,m.occurred_at,m.user_name,m.origin,
 m.origin_description,m.origin_type,m.origin_id::text,d.olist_id
 FROM replica.stock_movement_logs m
 JOIN replica.stock_items s ON s.account_id=m.account_id AND s.id=m.stock_item_id
 JOIN replica.deposits d ON d.account_id=m.account_id AND d.id=m.deposit_id
 WHERE m.account_id=$1 AND s.olist_id=800 AND m.olist_id=71`, account).Scan(&kind, &quantity, &price, &movedAt,
			&user, &origin, &originDescription, &originType, &originID, &movedDeposit); err != nil {
			t.Fatal(err)
		}
		if kind != "E" || quantity != "3.5" || price != "10" || user != "Ana" || origin != "ajuste_manual" ||
			originDescription != "Manual" || originType != "pedido" || originID != "42" || movedDeposit != 9 {
			t.Fatalf("movement for %s: %q %q %q %q %q %q %q %q deposit %d", account, kind, quantity, price,
				user, origin, originDescription, originType, originID, movedDeposit)
		}
		// A local date-time is Brasília time, so it is stored with that offset.
		want := recentAt + " 17:30:00"
		if movedAt.UTC().Format(time.DateTime) != want {
			t.Fatalf("movement time for %s = %s, want %s", account, movedAt.UTC(), want)
		}
	}
	// The first load reads the whole history: the request starts before the
	// reviewed date by the registry margin.
	if from, _ := windowFrom.Load().(string); from != "2014-12-30" {
		t.Fatalf("the first movement request starts at %q", from)
	}

	movementState := func(id int64) (missed int, deleted bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT m.missed_scans,m.deleted_at IS NOT NULL FROM replica.stock_movement_logs m
 JOIN replica.stock_items s ON s.account_id=m.account_id AND s.id=m.stock_item_id
 WHERE m.account_id=$1 AND s.olist_id=800 AND m.olist_id=$2`, firstReplicaAccount, id).Scan(&missed, &deleted); err != nil {
			t.Fatal(err)
		}
		return missed, deleted
	}
	movementDeposit := func(id int64) *int64 {
		t.Helper()
		var deposit *int64
		if err := pool.QueryRow(ctx, `SELECT m.deposit_id FROM replica.stock_movement_logs m
 JOIN replica.stock_items s ON s.account_id=m.account_id AND s.id=m.stock_item_id
 WHERE m.account_id=$1 AND s.olist_id=800 AND m.olist_id=$2`, firstReplicaAccount, id).Scan(&deposit); err != nil {
			t.Fatal(err)
		}
		return deposit
	}

	// A changed detail replaces the balances it does not carry, and a movement
	// line that omits its deposit keeps the stored reference.
	slim.Store(true)
	depositField.Store(1)
	edit.Add(1)
	run(firstReplicaAccount)
	// The whole history was read once, so this run read the recent window only.
	if from, _ := windowFrom.Load().(string); from == "2014-12-30" {
		t.Fatalf("the later movement request still reads the whole history: %q", from)
	}
	if deposit := movementDeposit(71); deposit == nil || *deposit == 0 {
		t.Fatalf("an absent deposit field cleared the reference: %v", deposit)
	}
	if missed, deleted := movementState(61); missed != 0 || deleted {
		t.Fatalf("the recent window touched the old movement: missed %d, deleted %t", missed, deleted)
	}
	var missedDeposit int
	var deletedDeposit bool
	if err := pool.QueryRow(ctx, `SELECT d.missed_scans,d.deleted_at IS NOT NULL FROM replica.stock_item_deposits d
 JOIN replica.stock_items s ON s.account_id=d.account_id AND s.id=d.stock_item_id
 WHERE d.account_id=$1 AND s.olist_id=800 AND d.olist_id=10`, firstReplicaAccount).Scan(&missedDeposit, &deletedDeposit); err != nil {
		t.Fatal(err)
	}
	if missedDeposit != 1 || !deletedDeposit {
		t.Fatalf("after one detail without the deposit: missed %d, deleted %t", missedDeposit, deletedDeposit)
	}
	// The movement that the recent window did not return counts once, and the
	// old movement outside the window still keeps no count.
	forgetMovement.Store(true)
	depositField.Store(2)
	edit.Add(1)
	run(firstReplicaAccount)
	if missed, deleted := movementState(72); missed != 1 || deleted {
		t.Fatalf("after one recent window without the movement: missed %d, deleted %t", missed, deleted)
	}
	if missed, deleted := movementState(61); missed != 0 || deleted {
		t.Fatalf("the recent window touched the old movement: missed %d, deleted %t", missed, deleted)
	}
	// An explicit null clears the reference.
	if deposit := movementDeposit(71); deposit != nil {
		t.Fatalf("a null deposit field kept the reference %d", *deposit)
	}
	// A second recent window without the movement retires it.
	depositField.Store(3)
	edit.Add(1)
	run(firstReplicaAccount)
	if missed, deleted := movementState(72); missed != 2 || !deleted {
		t.Fatalf("after two recent windows without the movement: missed %d, deleted %t", missed, deleted)
	}
	if missed, deleted := movementState(61); missed != 0 || deleted {
		t.Fatalf("the recent window touched the old movement: missed %d, deleted %t", missed, deleted)
	}
	// A zero clears the reference too, and the removed deposit is retired.
	if deposit := movementDeposit(71); deposit != nil {
		t.Fatalf("a zero deposit field kept the reference %d", *deposit)
	}
	var retiredDeposits int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.stock_item_deposits d
 JOIN replica.stock_items s ON s.account_id=d.account_id AND s.id=d.stock_item_id
 WHERE d.account_id=$1 AND s.olist_id=800 AND d.deleted_at IS NOT NULL`, firstReplicaAccount).Scan(&retiredDeposits); err != nil {
		t.Fatal(err)
	}
	if retiredDeposits != 1 {
		t.Fatalf("the removed deposit is not retired: %d rows", retiredDeposits)
	}

	// Only two complete sweeps tombstone the stock position, and its children
	// follow it.
	dropped.Store(true)
	for wantMissed := 1; wantMissed <= 2; wantMissed++ {
		run(firstReplicaAccount)
		var missed int
		var deleted bool
		if err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.stock_items
 WHERE account_id=$1 AND olist_id=800`, firstReplicaAccount).Scan(&missed, &deleted); err != nil {
			t.Fatal(err)
		}
		if missed != wantMissed || deleted != (wantMissed == 2) {
			t.Fatalf("stock sweep %d: missed %d, deleted %t", wantMissed, missed, deleted)
		}
	}
	for _, query := range []struct {
		name string
		sql  string
	}{
		{"deposits", `SELECT count(*) FROM replica.stock_item_deposits d
 JOIN replica.stock_items s ON s.account_id=d.account_id AND s.id=d.stock_item_id
 WHERE d.account_id=$1 AND s.olist_id=800 AND d.deleted_at IS NOT NULL`},
		{"movements", `SELECT count(*) FROM replica.stock_movement_logs m
 JOIN replica.stock_items s ON s.account_id=m.account_id AND s.id=m.stock_item_id
 WHERE m.account_id=$1 AND s.olist_id=800 AND m.deleted_at IS NOT NULL`},
	} {
		var retired int
		if err := pool.QueryRow(ctx, query.sql, firstReplicaAccount).Scan(&retired); err != nil {
			t.Fatal(err)
		}
		if retired == 0 {
			t.Fatalf("the %s of the deleted stock position are not retired", query.name)
		}
	}
	// The tombstone ends the observation of both owned collections, so a read
	// that uses them is not answered as complete (D0079).
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.stock_items
 WHERE account_id=$1 AND olist_id=800 AND (deposits_checked_at IS NOT NULL OR deposits_revision IS NOT NULL
  OR movements_checked_at IS NOT NULL OR movements_revision IS NOT NULL)`, firstReplicaAccount).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 0 {
		t.Fatal("a tombstoned stock position kept its collection observations")
	}
	// A revival with no observation reads the whole movement history again, so the
	// movement that the tombstone retired comes back.
	dropped.Store(false)
	windowFrom.Store("")
	edit.Add(1)
	run(firstReplicaAccount)
	if from, _ := windowFrom.Load().(string); from != "2014-12-30" {
		t.Fatalf("the revived stock position read the request %q, want the whole history", from)
	}
	if missed, deleted := movementState(61); missed != 0 || deleted {
		t.Fatalf("the older movement after the revival: missed %d, deleted %t", missed, deleted)
	}
	var revived int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM replica.stock_items
 WHERE account_id=$1 AND olist_id=800 AND deleted_at IS NULL
  AND deposits_revision IS NOT NULL AND movements_revision IS NOT NULL`, firstReplicaAccount).Scan(&revived); err != nil {
		t.Fatal(err)
	}
	if revived != 1 {
		t.Fatal("the revived stock position has no collection observations")
	}

	// The second account keeps its own rows with the same Olist IDs.
	var other, otherSku string
	var otherDeleted bool
	if err := pool.QueryRow(ctx, `SELECT s.list_item->>'nome',s.list_item->>'sku',s.deleted_at IS NOT NULL FROM replica.stock_items s
 WHERE s.account_id=$1 AND s.olist_id=800`, secondReplicaAccount).Scan(&other, &otherSku, &otherDeleted); err != nil {
		t.Fatal(err)
	}
	if other != "Stock second" || otherSku != "K-second" || otherDeleted {
		t.Fatalf("second-account stock = %q, sku %q, deleted %t", other, otherSku, otherDeleted)
	}

	// A malformed answer that carries the same deposit twice fails the whole
	// observation, so the stored balance stays.
	duplicateDeposit.Store(true)
	edit.Add(1)
	// The previous failure is cleared by a successful read of the first detail,
	// so the duplicate is the next recorded failure.
	runExpectError(firstReplicaAccount, "duplicate child identity")
	duplicateDeposit.Store(false)
	var keptBalance string
	if err := pool.QueryRow(ctx, `SELECT d.balance::text FROM replica.stock_item_deposits d
 JOIN replica.stock_items s ON s.account_id=d.account_id AND s.id=d.stock_item_id
 WHERE d.account_id=$1 AND s.olist_id=800 AND d.olist_id=9 AND d.deleted_at IS NULL`, firstReplicaAccount).Scan(&keptBalance); err != nil {
		t.Fatal(err)
	}
	if keptBalance != "12.5" {
		t.Fatalf("a duplicate deposit replaced the balance with %q", keptBalance)
	}
}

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
	day := func(offset int) time.Time { return time.Now().AddDate(0, 0, offset) }
	addDays := func(date string, days int) string {
		t.Helper()
		parsed, err := time.Parse(time.DateOnly, date)
		if err != nil {
			t.Fatal(err)
		}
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
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return window.Store(ctx, tx, account, 800, 0, revision, bounds, page(bodies...))
		}); err != nil {
			t.Fatal(err)
		}
	}
	state := func(id int64) (missed int, deleted bool) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.stock_movement_logs
 WHERE account_id=$1 AND olist_id=$2`, account, id).Scan(&missed, &deleted); err != nil {
			t.Fatal(err)
		}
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
