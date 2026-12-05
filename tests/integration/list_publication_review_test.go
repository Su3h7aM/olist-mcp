//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestNewestFirstSweepReadsPastFirstTotal(t *testing.T) {
	var offsets []int
	pool := newOrderReplicaPool(t)
	sweep := newOrderSweep(t, pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		params, err := url.ParseQuery(req.RawQuery)
		if err != nil {
			return nil, err
		}
		offset, err := strconv.Atoi(params.Get("offset"))
		if err != nil || req.Path != "/pedidos" {
			return nil, fmt.Errorf("unexpected list request %s %s", req.Path, req.RawQuery)
		}
		total := 298 + 3*len(offsets)
		offsets = append(offsets, offset)
		page := replica.ListPage{Items: []json.RawMessage{}}
		page.Page.Limit, page.Page.Offset, page.Page.Total = 100, int64(offset), int64(total)
		for index := offset; index < min(total, offset+100); index++ {
			id := total - index
			page.Items = append(page.Items, json.RawMessage(fmt.Sprintf(`{"id":%d,"numeroPedido":%d}`, id, id)))
		}
		body, err := json.Marshal(page)
		return &olist.Response{Status: http.StatusOK, Body: body}, err
	})
	sweep.run()
	read := query.NewOrders(pool)
	if !slices.Equal(offsets, []int{0, 100, 198, 296}) {
		t.Fatalf("list offsets = %v, want [0 100 198 296]", offsets)
	}
	assertPublishedOrders(t, read, 298, url.Values{"offset": {"297"}}, []int{1})
}

func TestSweepConfirmsSecondMissWithDetail(t *testing.T) {
	var checks []string
	missing := false
	pool := newOrderReplicaPool(t)
	sweep := newOrderSweep(t, pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/pedidos":
			body := splitOrderListBody(44, 43, 42, 41, 40)
			if missing {
				body = splitOrderListBody(44, 40)
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
		case "/pedidos/43":
			checks = append(checks, req.Path)
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":43,"numeroPedido":430}`)}, nil
		case "/pedidos/42":
			checks = append(checks, req.Path)
			return &olist.Response{Status: http.StatusNotFound}, nil
		case "/pedidos/41":
			checks = append(checks, req.Path)
			return &olist.Response{Status: http.StatusBadGateway}, nil
		default:
			return nil, fmt.Errorf("unexpected detail request %s", req.Path)
		}
	})
	sweep.run()
	missing = true
	sweep.run()
	if len(checks) != 0 {
		t.Fatalf("detail requests after one miss = %v", checks)
	}
	sweep.run()
	read := query.NewOrders(pool)
	assertPublishedOrders(t, read, 3, nil, []int{43, 44, 40})
	slices.Sort(checks)
	if !slices.Equal(checks, []string{"/pedidos/41", "/pedidos/42", "/pedidos/43"}) {
		t.Fatalf("detail requests after two misses = %v", checks)
	}
	body, err := read.Read(t.Context(), firstReplicaAccount, replica.GetOrder, 43, nil)
	var detail struct{ NumeroPedido int }
	if err != nil || json.Unmarshal(body, &detail) != nil || detail.NumeroPedido != 430 {
		t.Fatalf("confirmed detail = %s, %v", body, err)
	}
	for id, want := range map[int]int{41: 1, 42: 2, 43: 0} {
		var misses int
		var deleted bool
		if err := pool.QueryRow(t.Context(), `SELECT missed_scans,deleted_at IS NOT NULL FROM replica.orders WHERE account_id=$1 AND olist_id=$2`, firstReplicaAccount, id).Scan(&misses, &deleted); err != nil {
			t.Fatal(err)
		}
		if misses != want || deleted != (want == 2) {
			t.Errorf("order %d missed %d times, deleted %t", id, misses, deleted)
		}
	}
}

// A deferral in the middle of the detail check of second misses publishes
// nothing and keeps the checked candidates. The later leases go on from the
// saved candidate and publish the tombstones.
func TestSweepConfirmationKeepsItsProgressOverADeferral(t *testing.T) {
	checks := map[string]int{}
	missing, deferring := false, false
	pool := newOrderReplicaPool(t)
	sweep := newOrderSweep(t, pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/pedidos":
			body := splitOrderListBody(44, 43, 42, 41, 40)
			if missing {
				body = splitOrderListBody(44, 40)
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
		case "/pedidos/41", "/pedidos/42", "/pedidos/43":
			checks[req.Path]++
			if deferring && req.Path == "/pedidos/43" {
				return nil, &jobs.Deferral{}
			}
			return &olist.Response{Status: http.StatusNotFound}, nil
		default:
			return nil, fmt.Errorf("unexpected request %s", req.Path)
		}
	})
	sweep.run()
	missing = true
	sweep.run()
	deferring = true
	sweep.clock.Add(25 * time.Hour)
	for range 6 {
		if sweep.lease() {
			t.Fatal("sweep completed while its last check waits")
		}
	}
	read := query.NewOrders(pool)
	assertPublishedOrders(t, read, 2, nil, []int{44, 40})
	if confirm := sweep.checkpoint().Confirm; confirm == nil || confirm.After != 42 || !slices.Equal(confirm.Missing, []int64{41, 42}) {
		t.Fatalf("saved check = %+v, want 41 and 42 missing", confirm)
	}
	var deleted int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.orders WHERE account_id=$1 AND deleted_at IS NOT NULL`, firstReplicaAccount).Scan(&deleted); err != nil || deleted != 0 {
		t.Fatalf("tombstones while the check waits = %d, %v", deleted, err)
	}
	deferring = false
	for leases := 1; !sweep.lease(); leases++ {
		if leases == 12 {
			t.Fatal("sweep did not complete")
		}
	}
	// The six leases: start, last page, then 41, 42 and a deferred check of 43
	// in one lease, and three more deferred checks of 43.
	if want := map[string]int{"/pedidos/41": 1, "/pedidos/42": 1, "/pedidos/43": 5}; !maps.Equal(checks, want) {
		t.Errorf("detail requests = %v, want %v", checks, want)
	}
	assertPublishedOrders(t, read, 2, nil, []int{44, 40})
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.orders WHERE account_id=$1 AND deleted_at IS NOT NULL AND missed_scans=2`, firstReplicaAccount).Scan(&deleted); err != nil || deleted != 3 {
		t.Fatalf("tombstones after the check = %d, %v; want 3", deleted, err)
	}
}

// A confirm transaction that fails keeps the saved cursor before its candidate:
// the next lease checks the candidate again, and the sweep keeps the record.
// The test fetch reports its calls as production does, so the failure path
// saves the progress of the lease.
func TestSweepConfirmationFailureKeepsItsCandidate(t *testing.T) {
	checks := map[string]int{}
	missing := false
	pool := newOrderReplicaPool(t)
	sweep := newOrderSweep(t, pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		switch req.Path {
		case "/pedidos":
			body := splitOrderListBody(44, 43, 42, 41, 40)
			if missing {
				body = splitOrderListBody(44, 40)
			}
			return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
		case "/pedidos/41", "/pedidos/43":
			checks[req.Path]++
			return &olist.Response{Status: http.StatusNotFound}, nil
		case "/pedidos/42":
			checks[req.Path]++
			return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":42,"numeroPedido":420}`)}, nil
		default:
			return nil, fmt.Errorf("unexpected request %s", req.Path)
		}
	})
	sweep.run()
	missing = true
	sweep.run()
	sweep.runToConfirmation()
	// The store of order 42 fails one time with a deadlock.
	if _, err := pool.Exec(t.Context(), `CREATE SEQUENCE fail_once;
CREATE FUNCTION fail_once() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF nextval('fail_once') = 1 THEN
    RAISE EXCEPTION 'fictional deadlock' USING ERRCODE = '40P01';
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER fail_once BEFORE INSERT OR UPDATE ON replica.orders FOR EACH ROW
  WHEN (NEW.olist_id = 42) EXECUTE FUNCTION fail_once()`); err != nil {
		t.Fatal(err)
	}
	if sweep.lease() {
		t.Fatal("sweep completed after a failed check")
	}
	if confirm := sweep.checkpoint().Confirm; confirm == nil || confirm.After != 41 || !slices.Equal(confirm.Missing, []int64{41}) || len(confirm.Retained) != 0 {
		t.Fatalf("saved check after the failure = %+v, want 41 missing and nothing after it", confirm)
	}
	ctx := t.Context()
	for leases := 0; sweep.checkpoint().Stage != ""; leases++ {
		if leases == 4 {
			t.Fatal("sweep did not complete")
		}
		sweep.retryLease()
	}
	if want := map[string]int{"/pedidos/41": 1, "/pedidos/42": 2, "/pedidos/43": 1}; !maps.Equal(checks, want) {
		t.Errorf("detail requests = %v, want %v", checks, want)
	}
	assertPublishedOrders(t, query.NewOrders(pool), 3, nil, []int{42, 44, 40})
	var deleted bool
	if err := pool.QueryRow(ctx, `SELECT deleted_at IS NOT NULL FROM replica.orders WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount).Scan(&deleted); err != nil || deleted {
		t.Fatalf("order 42 deleted %t, %v", deleted, err)
	}
}

// The detail check of many second misses goes in batches: 500 candidates need
// a bounded number of leases, not one lease for each candidate.
func TestSweepConfirmsManyCandidatesInBatches(t *testing.T) {
	const orders = 500
	listed, checks := true, 0
	pool := newOrderReplicaPool(t)
	sweep := newOrderSweep(t, pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path != "/pedidos" {
			checks++
			return &olist.Response{Status: http.StatusNotFound}, nil
		}
		if !listed {
			return &olist.Response{Status: http.StatusOK, Body: []byte(splitEmptyOrderListBody)}, nil
		}
		params, err := url.ParseQuery(req.RawQuery)
		if err != nil {
			return nil, err
		}
		offset, err := strconv.Atoi(params.Get("offset"))
		if err != nil {
			return nil, err
		}
		page := replica.ListPage{Items: []json.RawMessage{}}
		page.Page.Limit, page.Page.Offset, page.Page.Total = 100, int64(offset), orders
		for index := offset; index < min(orders, offset+100); index++ {
			page.Items = append(page.Items, json.RawMessage(fmt.Sprintf(`{"id":%d,"numeroPedido":%d}`, orders-index, orders-index)))
		}
		body, err := json.Marshal(page)
		return &olist.Response{Status: http.StatusOK, Body: body}, err
	})
	sweep.run()
	listed = false
	sweep.run()
	sweep.clock.Add(25 * time.Hour)
	// Start, the empty list page, 10 batches of 50 checks, and the publication.
	leases := 0
	var batches []int
	for done := false; !done; leases++ {
		if leases == 13 {
			t.Fatalf("sweep did not complete in %d leases, %d checks", leases, checks)
		}
		before := checks
		done = sweep.lease()
		if checks > before {
			batches = append(batches, checks-before)
		}
	}
	if !slices.Equal(batches, slices.Repeat([]int{50}, 10)) {
		t.Errorf("checks in each lease = %v, want 10 leases of 50", batches)
	}
	var deleted int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM replica.orders WHERE account_id=$1 AND deleted_at IS NOT NULL`, firstReplicaAccount).Scan(&deleted); err != nil {
		t.Fatal(err)
	}
	if checks != orders || deleted != orders {
		t.Fatalf("%d checks and %d tombstones in %d leases, want %d of each", checks, deleted, leases, orders)
	}
}

func TestOrderWriteRequiresListObservation(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	recorder := replicasync.NewReadThrough(pool)
	observe := func(params url.Values, body string) {
		t.Helper()
		revision, err := recorder.Reserve(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := recorder.Record(ctx, firstReplicaAccount, replica.ListOrders, 0, revision, params, []byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	observe(nil, splitOrderListBody(42, 10))
	read := query.NewOrders(pool)
	assertPublishedOrders(t, read, 2, nil, []int{42, 10})
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		writeRevision, err := replica.ReserveRevision(ctx, tx)
		if err != nil {
			return err
		}
		if err := replica.ConfirmOrderWrite(ctx, tx, firstReplicaAccount, 42, writeRevision); err != nil {
			return err
		}
		return replica.StoreOrderDetail(ctx, tx, firstReplicaAccount, 42, writeRevision, []byte(`{"id":42,"numeroPedido":42,"situacao":2}`))
	}); err != nil {
		t.Fatal(err)
	}
	filter := url.Values{"situacao": {"3"}}
	assertThrough := func() {
		t.Helper()
		for _, params := range []url.Values{nil, filter} {
			if body, err := read.Read(ctx, firstReplicaAccount, replica.ListOrders, 0, params); body != nil || err != nil {
				t.Errorf("list with %v after write = %s, %v, want read-through", params, body, err)
			}
		}
	}
	assertThrough()
	observe(filter, splitOrderListBody(10))
	assertThrough()
	observe(url.Values{"situacao": {"2"}}, `{"itens":[{"id":42,"numeroPedido":42,"situacao":2}],"paginacao":{"limit":100,"offset":0,"total":1}}`)
	assertPublishedOrders(t, read, 2, nil, []int{42, 10})
	assertPublishedOrders(t, read, 1, filter, []int{10})
}

func TestPublishedListLearnsIDOrder(t *testing.T) {
	for _, test := range []struct {
		name          string
		initial, want []int
	}{
		{"descending", []int{3, 2, 1}, []int{5, 4, 3, 2, 1}},
		{"ascending", []int{1, 2, 3}, []int{1, 2, 3, 4, 5}},
		{"unknown", []int{2, 1, 3}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			pool := newOrderReplicaPool(t)
			recorder := replicasync.NewReadThrough(pool)
			observe := func(params url.Values, ids ...int) {
				t.Helper()
				revision, err := recorder.Reserve(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if err := recorder.Record(t.Context(), firstReplicaAccount, replica.ListOrders, 0, revision, params, []byte(splitOrderListBody(ids...))); err != nil {
					t.Fatal(err)
				}
			}
			read := query.NewOrders(pool)
			observe(nil, test.initial...)
			assertPublishedOrders(t, read, 3, nil, test.initial)
			observe(url.Values{"situacao": {"3"}}, 4, 5)
			if test.want == nil {
				if body, err := read.Read(t.Context(), firstReplicaAccount, replica.ListOrders, 0, nil); body != nil || err != nil {
					t.Fatalf("list with unpositioned rows of unknown order = %s, %v, want read-through", body, err)
				}
				return
			}
			assertPublishedOrders(t, read, 5, nil, test.want)
		})
	}
}

func TestListPublicationUpgrade071(t *testing.T) {
	ctx := t.Context()
	pool := replicaDatabaseBefore(t, "071_list_publication.sql")
	for _, statement := range []string{
		`INSERT INTO accounts (id,slug,name) VALUES ($1,'first','First'),($2,'second','Second')`,
		`INSERT INTO replica.orders (account_id,olist_id,raw,revision,list_item,list_revision,scan_revision,list_position)
 VALUES ($1,1,'{}',5,'{"id":1}',5,5,0),($1,2,'{}',5,'{"id":2}',5,5,1),($1,3,'{}',7,'{"id":3}',7,NULL,NULL),
        ($2,1,'{}',9,'{"id":1}',9,9,0),($2,2,'{}',5,'{"id":2}',5,5,1)`,
		`INSERT INTO replica.orders_scan (account_id,revision,ready) VALUES ($1,5,false),($2,9,false)`,
		`INSERT INTO jobs (kind,account_id,idempotency_key,payload,checkpoint,next_run_at)
 VALUES ('sync-products',$1,'sync-products','null','{"Sweep":5,"Stage":"list"}',statement_timestamp()),
        ('sync-orders',$2,'sync-orders','null','{"Sweep":9,"Stage":"list"}',statement_timestamp())`,
		`INSERT INTO replica_coverage (account_id,resource,list_observed_at,last_sync,list_revision,initial_load_done)
 VALUES ($1,'orders',statement_timestamp()-interval '3 minutes',statement_timestamp()-interval '2 minutes',5,true),
        ($2,'orders',statement_timestamp()-interval '3 minutes',statement_timestamp()-interval '2 minutes',5,true)`,
	} {
		if _, err := pool.Exec(ctx, statement, firstReplicaAccount, secondReplicaAccount); err != nil {
			t.Fatal(err)
		}
	}
	if err := storage.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	read := query.NewOrders(pool)
	assertPublishedOrders(t, read, 3, nil, []int{1, 2, 3})
	if body, err := read.Read(ctx, secondReplicaAccount, replica.ListOrders, 0, nil); body != nil || err != nil {
		t.Fatalf("list with overwritten positions = %s, %v, want read-through", body, err)
	}
	var stale, active int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE account_id=$1),count(*) FILTER (WHERE account_id=$2 AND revision=9)
 FROM replica.orders_scan`, firstReplicaAccount, secondReplicaAccount).Scan(&stale, &active); err != nil || stale != 0 || active != 1 {
		t.Fatalf("scan rows: stale=%d, active=%d, error=%v", stale, active, err)
	}
}

// orderSweep drives the order list job of the first account, one lease at a
// time.
type orderSweep struct {
	t       *testing.T
	pool    *pgxpool.Pool
	queue   *jobs.Queue
	clock   *testClock
	handler jobs.Handler
}

func newOrderSweep(t *testing.T, pool *pgxpool.Pool, fetch func(context.Context, string, olist.Request) (*olist.Response, error)) *orderSweep {
	t.Helper()
	kind := replicasync.JobKind(replica.Orders)
	queue := jobs.NewQueue(pool)
	clock := &testClock{now: time.Now().UTC()}
	if _, err := queue.Enqueue(t.Context(), jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	return &orderSweep{t: t, pool: pool, queue: queue, clock: clock, handler: replicasync.HandlersWithClock(pool, fetch, clock.Now)[kind]}
}

// runToConfirmation makes a full list due and runs leases until its pages are
// stored and the detail check of its second misses is next.
func (s *orderSweep) runToConfirmation() {
	s.t.Helper()
	s.clock.Add(25 * time.Hour)
	for leases := 0; s.checkpoint().Confirm == nil; leases++ {
		if leases == 4 || s.lease() {
			s.t.Fatal("sweep did not reach its detail check")
		}
	}
}

// retryLease runs one lease of the list job now, also while it waits for the
// retry of a failure. It keeps the attempts of the job.
func (s *orderSweep) retryLease() {
	s.t.Helper()
	ctx, kind := s.t.Context(), replicasync.JobKind(replica.Orders)
	if _, err := s.pool.Exec(ctx, `UPDATE jobs SET next_run_at=statement_timestamp() WHERE kind=$1 AND state='pending'`, kind); err != nil {
		s.t.Fatal(err)
	}
	driveMap(s.t, ctx, s.queue, map[string]jobs.Handler{kind: s.handler}, 1, nil)
}

// run makes a full list due and runs leases until the list completes.
func (s *orderSweep) run() {
	s.t.Helper()
	s.clock.Add(25 * time.Hour)
	for range 12 {
		if s.lease() {
			return
		}
	}
	s.t.Fatal("sweep did not complete")
}

// lease runs one lease of the list job and reports whether the list completed.
func (s *orderSweep) lease() bool {
	s.t.Helper()
	ctx, kind := s.t.Context(), replicasync.JobKind(replica.Orders)
	wakeTestJob(s.t, ctx, s.pool, kind)
	driveMap(s.t, ctx, s.queue, map[string]jobs.Handler{kind: s.handler}, 1, nil)
	return s.checkpoint().Stage == ""
}

func (s *orderSweep) checkpoint() replicasync.Checkpoint {
	s.t.Helper()
	return splitCheckpoint(s.t, s.t.Context(), s.pool, firstReplicaAccount, replicasync.JobKind(replica.Orders))
}
