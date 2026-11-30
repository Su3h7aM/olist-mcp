//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/catalog"
	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/policy"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestTypedListStaysFreshAcrossSyncs(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	resource := replica.Orders
	const listDuration = 20 * time.Second
	const startLead = listDuration + 5*time.Second
	// The durable queue uses the database clock. Keep the first four synthetic
	// starts in its past and let a permit release each real job handler step.
	first := time.Now().UTC().Truncate(time.Microsecond).Add(-3*(resource.Interval-startLead) - time.Minute)
	var clock atomic.Int64
	setTime := func(at time.Time) { clock.Store(at.UnixNano()) }
	now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
	setTime(first)

	var listCalls atomic.Int32
	var multiPage, forceFull atomic.Bool
	failPage := make(chan struct{})
	pageInFlight := make(chan struct{})
	kind := replicasync.JobKind(resource)
	handler := replicasync.HandlersWithClock(pool, func(ctx context.Context, _ string, req olist.Request) (*olist.Response, error) {
		ok := func(body []byte) (*olist.Response, error) {
			return &olist.Response{Status: http.StatusOK, Body: body}, nil
		}
		if req.Path != "/pedidos" {
			id, err := strconv.Atoi(strings.TrimPrefix(req.Path, "/pedidos/"))
			if err != nil {
				return nil, err
			}
			return ok(fmt.Appendf(nil, `{"id":%d,"numeroPedido":%d}`, id, id))
		}
		listCalls.Add(1)
		params, err := url.ParseQuery(req.RawQuery)
		if err != nil {
			return nil, err
		}
		offset, _ := strconv.Atoi(params.Get("offset"))
		items := []map[string]int{}
		add := func(id int) { items = append(items, map[string]int{"id": id, "numeroPedido": id}) }
		total := 0
		switch {
		case params.Get("dataAtualizacao") != "":
			clock.Add(int64(listDuration))
		case !multiPage.Load():
			clock.Add(int64(listDuration))
			add(1)
			add(101)
			total = 2
		case offset == 0:
			clock.Add(int64(listDuration / 2))
			for id := 1; id <= replicasync.PageSize; id++ {
				add(id)
			}
			total = 101
		default:
			select {
			case <-failPage:
				add(101)
				total = 101
			default:
				close(pageInFlight)
				select {
				case <-failPage:
				case <-ctx.Done():
				}
				return &olist.Response{Status: http.StatusServiceUnavailable}, nil
			}
		}
		body, err := json.Marshal(map[string]any{"itens": items, "paginacao": map[string]int{"limit": replicasync.PageSize, "offset": offset, "total": total}})
		if err != nil {
			return nil, err
		}
		return ok(body)
	}, now)[kind]
	queue := jobs.NewQueue(pool)
	request := jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind}
	jobID, err := queue.Enqueue(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	permit, completed := make(chan struct{}), make(chan error, 1)
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, map[string]jobs.Handler{kind: func(run context.Context, work *jobs.Work) error {
		select {
		case <-permit:
			if forceFull.Swap(false) {
				var saved replicasync.Checkpoint
				if err := json.Unmarshal(work.Checkpoint, &saved); err != nil {
					completed <- err
					return err
				}
				saved.LastFull = time.Time{}
				work.Checkpoint, _ = json.Marshal(saved)
			}
			err := handler(run, work)
			completed <- err
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	advance := func() {
		t.Helper()
		select {
		case permit <- struct{}{}:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	waitStep := func() error {
		t.Helper()
		select {
		case err := <-completed:
			return err
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return ctx.Err()
		}
	}
	step := func() {
		t.Helper()
		advance()
		if err := waitStep(); err != nil {
			t.Fatal(err)
		}
	}
	job := func() (replicasync.Checkpoint, time.Time, int) {
		t.Helper()
		var saved replicasync.Checkpoint
		var next time.Time
		var attempts int
		if err := pool.QueryRow(ctx, `SELECT checkpoint,next_run_at,attempts FROM jobs WHERE id=$1`, jobID).Scan(&saved, &next, &attempts); err != nil {
			t.Fatal(err)
		}
		return saved, next, attempts
	}

	reader, err := query.NewTypedReaderWithClock(ctx, pool, now)
	if err != nil {
		t.Fatal(err)
	}
	credential := &policy.Credential{ID: "reader", Accounts: map[string]map[catalog.Scope]policy.Grant{
		"first": {catalog.ParseScope("orders:read"): nil},
	}}
	const list = `{"entity":"orders","accounts":["first"],"fields":["id"]`
	read := func(extra string) (query.ReadPage, error) {
		return reader.Read(ctx, credential, json.RawMessage(list+extra+"}"), query.ReadActions{
			Resolve: func(context.Context, string) (string, error) { return firstReplicaAccount, nil },
			Demand: func(ctx context.Context, account string, resource replica.Resource) (time.Duration, error) {
				return replicasync.RequestList(ctx, pool, account, resource, now)
			},
		})
	}
	warm := func(extra string, ids ...int) query.ReadPage {
		t.Helper()
		before := listCalls.Load()
		page, err := read(extra)
		if err != nil || len(page.Rows) != len(ids) || listCalls.Load() != before {
			t.Fatalf("at %s, list = %+v, error = %v, want IDs %v from the replica", now(), page, err, ids)
		}
		for i, id := range ids {
			var row struct{ ID int }
			if err := json.Unmarshal(page.Rows[i].Data, &row); err != nil || row.ID != id {
				t.Fatalf("row %d = %s, want ID %d", i, page.Rows[i].Data, id)
			}
		}
		return page
	}
	var stableCursor string
	for cycle := range 3 {
		started := now()
		step()
		if cycle > 0 {
			warm("", 1, 101)
		}
		step()
		warm("", 1, 101)
		for state, _, _ := job(); state.Stage != ""; state, _, _ = job() {
			step()
		}
		_, next, _ := job()
		if want := started.Add(resource.Interval - startLead); !next.Equal(want) {
			t.Fatalf("next start = %s, want %s", next, want)
		}
		if cycle == 0 {
			stableCursor = warm(`,"limit":1`, 1).Cursor
			if stableCursor == "" {
				t.Fatal("missing initial cursor")
			}
		} else {
			warm(fmt.Sprintf(`,"limit":1,"cursor":%q`, stableCursor), 101)
		}
		setTime(next.Add(-time.Microsecond))
		warm("", 1, 101)
		setTime(next)
	}
	if got := listCalls.Load(); got != 3 {
		t.Fatalf("list calls across three cycles = %d", got)
	}
	cadence := now().Sub(first) / 3
	t.Logf("One list call per cycle. Requests per hour at the old cadence: %.3f. New measured cadence: %.3f.",
		float64(time.Hour)/float64(resource.Interval), float64(time.Hour)/float64(cadence))

	// Force the next daily full sweep. The worker has already claimed its next
	// step, so use a fresh job checkpoint when the permit is released.
	multiPage.Store(true)
	cursor := warm(`,"limit":1`, 1).Cursor
	if cursor == "" {
		t.Fatal("missing cursor")
	}
	started := now()
	forceFull.Store(true)
	step()
	warm(fmt.Sprintf(`,"limit":1,"cursor":%q`, cursor), 101)
	step()
	warm(`,"offset":100`, 101)
	if _, err := read(fmt.Sprintf(`,"limit":1,"cursor":%q`, cursor)); query.PublicReadError(err).Code != "invalid_cursor" {
		t.Fatalf("cursor after observing new IDs 2 through 100: %v", err)
	}
	resumedCursor := warm(`,"limit":1`, 1).Cursor
	if resumedCursor == "" {
		t.Fatal("missing cursor after restart")
	}
	advance()
	select {
	case <-pageInFlight:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	setTime(started.Add(startLead + time.Second))
	if _, err := read(""); query.PublicReadError(err).Code != "data_not_ready" || query.PublicReadError(err).RetryAfter != 1 {
		t.Fatalf("overdue running list: %+v, %v", query.PublicReadError(err), err)
	}
	close(failPage)
	if err := waitStep(); err == nil {
		t.Fatal("fake list failure succeeded")
	}
	for _, next, attempts := job(); ; _, next, attempts = job() {
		if attempts == 1 {
			setTime(next)
			break
		}
		select {
		case <-time.After(time.Millisecond):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if _, err := read(""); query.PublicReadError(err).Code != "data_not_ready" || query.PublicReadError(err).RetryAfter != int(listDuration.Seconds()) {
		t.Fatalf("failed list: %+v, %v", query.PublicReadError(err), err)
	}
	step()
	warm(`,"offset":100`, 101)
	if _, err := read(fmt.Sprintf(`,"limit":1,"cursor":%q`, cursor)); query.PublicReadError(err).Code != "invalid_cursor" {
		t.Fatalf("cursor after full-sweep publication: %v", err)
	}
	warm(fmt.Sprintf(`,"limit":1,"cursor":%q`, resumedCursor), 2)
}
