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

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/query"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestListStaysFreshAcrossSyncs(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	resource := replica.Orders
	const listDuration = 20 * time.Second
	// The durable queue uses the database clock. Keep the first four synthetic
	// starts in its past and let a permit release each real job handler step.
	first := time.Now().UTC().Truncate(time.Microsecond).Add(-3*(listDuration+resource.Cadence.List) - time.Minute)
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

	read := query.NewOrders(pool)
	warm := func(limit, offset int, total int64, ids ...int) {
		t.Helper()
		params := url.Values{"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(offset)}}
		assertPublishedOrders(t, read, total, params, ids)
	}
	cold := func() {
		t.Helper()
		if body, err := read.Read(ctx, firstReplicaAccount, replica.ListOrders, 0, nil); body != nil || err != nil {
			t.Fatalf("expired list read = %s: %v", body, err)
		}
	}

	for cycle := range 3 {
		started := now()
		step()
		if cycle > 0 {
			warm(100, 0, 2, 1, 101)
		}
		step()
		warm(100, 0, 2, 1, 101)
		for state, _, _ := job(); state.Stage != ""; state, _, _ = job() {
			step()
		}
		_, next, _ := job()
		// The next run starts one list period after the run completes.
		if want := started.Add(listDuration + resource.Cadence.List); !next.Equal(want) {
			t.Fatalf("next start = %s, want %s", next, want)
		}
		warm(1, 1, 2, 101)
		setTime(next.Add(-time.Microsecond))
		// The mirror reads the age on the database clock, so age the
		// observation by one list period: the age just before the next start.
		if _, err := pool.Exec(ctx, `UPDATE replica_coverage SET list_observed_at=statement_timestamp()-$3::interval
 WHERE account_id=$1 AND resource=$2`, firstReplicaAccount, resource.Name, resource.Cadence.List); err != nil {
			t.Fatal(err)
		}
		warm(100, 0, 2, 1, 101)
		setTime(next)
	}
	if got := listCalls.Load(); got != 3 {
		t.Fatalf("list calls across three cycles = %d", got)
	}

	// Force the next daily full sweep. The worker has already claimed its next
	// step, so use a fresh job checkpoint when the permit is released.
	multiPage.Store(true)
	warm(1, 0, 2, 1)
	forceFull.Store(true)
	step()
	warm(1, 1, 2, 101)
	step()
	warm(1, 1, 2, 101)
	advance()
	select {
	case <-pageInFlight:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	warm(1, 1, 2, 101)
	if _, err := pool.Exec(ctx, `UPDATE replica_coverage SET list_observed_at=statement_timestamp()-$3::interval-interval '1 second'
 WHERE account_id=$1 AND resource=$2`, firstReplicaAccount, resource.Name, resource.Cadence.Fresh); err != nil {
		t.Fatal(err)
	}
	cold()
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
	cold()
	step()
	warm(100, 100, 101, 101)
	warm(1, 1, 101, 2)
}
