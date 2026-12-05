//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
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
	run := newOrderSweep(t, pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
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
	run()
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
	run := newOrderSweep(t, pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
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
	run()
	missing = true
	run()
	if len(checks) != 0 {
		t.Fatalf("detail requests after one miss = %v", checks)
	}
	run()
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

func newOrderSweep(t *testing.T, pool *pgxpool.Pool, fetch func(context.Context, string, olist.Request) (*olist.Response, error)) func() {
	t.Helper()
	ctx := t.Context()
	kind := replicasync.JobKind(replica.Orders)
	queue := jobs.NewQueue(pool)
	clock := &testClock{now: time.Now().UTC()}
	handler := replicasync.HandlersWithClock(pool, fetch, clock.Now)[kind]
	if _, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		clock.Add(25 * time.Hour)
		for range 12 {
			wakeTestJob(t, ctx, pool, kind)
			driveMap(t, ctx, queue, map[string]jobs.Handler{kind: handler}, 1, nil)
			if saved := splitCheckpoint(t, ctx, pool, firstReplicaAccount, kind); saved.Stage == "" {
				return
			}
		}
		t.Fatal("sweep did not complete")
	}
}
