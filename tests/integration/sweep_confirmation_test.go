//go:build integration

package integration

import (
	"context"
	"net/http"
	"path"
	"slices"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

// newConfirmationSweep returns an order sweep that stands before the detail
// check of orders 1 to count, which the last two full lists did not show.
// detail answers the checks.
func newConfirmationSweep(t *testing.T, count int, detail func(id int) (*olist.Response, error)) *orderSweep {
	t.Helper()
	var ids []int
	for id := 1; id <= count; id++ {
		ids = append(ids, id)
	}
	list := splitOrderListBody(ids...)
	sweep := newOrderSweep(t, newOrderReplicaPool(t), func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path == "/pedidos" {
			return &olist.Response{Status: http.StatusOK, Body: []byte(list)}, nil
		}
		return detail(mustAtoi(path.Base(req.Path)))
	})
	sweep.run()
	list = splitEmptyOrderListBody
	sweep.run()
	sweep.runToConfirmation()
	return sweep
}

func orderDetail(id int) *olist.Response {
	return &olist.Response{Status: http.StatusOK, Body: splitOrderDetailBody(id)}
}

// Each committed check is progress: failures that come between such commits
// never add up to a dead job. Here the first save of each order from 2 on fails.
func TestSweepConfirmationProgressClearsEarlierAttempts(t *testing.T) {
	sweep := newConfirmationSweep(t, 6, func(id int) (*olist.Response, error) { return orderDetail(id), nil })
	if _, err := sweep.pool.Exec(t.Context(), `CREATE SEQUENCE fail_2; CREATE SEQUENCE fail_3; CREATE SEQUENCE fail_4;
CREATE SEQUENCE fail_5; CREATE SEQUENCE fail_6;
CREATE FUNCTION fail_first_save() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF NEW.olist_id > 1 THEN
    IF nextval('fail_' || NEW.olist_id) = 1 THEN
      RAISE EXCEPTION 'fictional deadlock' USING ERRCODE = '40P01';
    END IF;
  END IF;
  RETURN NEW;
END $$;
CREATE TRIGGER fail_first_save BEFORE INSERT OR UPDATE ON replica.orders FOR EACH ROW EXECUTE FUNCTION fail_first_save()`); err != nil {
		t.Fatal(err)
	}
	kind := replicasync.JobKind(replica.Orders)
	for leases := 1; sweep.checkpoint().Stage != ""; leases++ {
		if leases == 15 {
			t.Fatal("sweep did not complete")
		}
		sweep.retryLease()
		if job := readOutageJob(t, sweep.pool, kind); job.state != "pending" || job.attempts > 1 {
			t.Fatalf("lease %d: job %+v, saved check %+v", leases, job, sweep.checkpoint().Confirm)
		}
	}
	assertListedOrders(t, sweep.pool, 1, 2, 3, 4, 5, 6)
}

// A detail that Olist returns proves that the order exists, also when the
// Gateway cannot store it: the order stays published, with its row failure.
func TestSweepConfirmationKeepsAnOrderWithARejectedDetail(t *testing.T) {
	sweep := newConfirmationSweep(t, 2, func(id int) (*olist.Response, error) {
		if id == 1 {
			return &olist.Response{Status: http.StatusNotFound}, nil
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(`{"id":2,"numeroPedido":"fictional"}`)}, nil
	})
	if !sweep.lease() {
		t.Fatalf("sweep did not publish: %+v", sweep.checkpoint().Confirm)
	}
	assertListedOrders(t, sweep.pool, 2)
	assertOutageDeletes(t, sweep.pool, 1)
	var failed int64
	if err := sweep.pool.QueryRow(t.Context(), `SELECT olist_id FROM replica_row_failures`).Scan(&failed); err != nil || failed != 2 {
		t.Fatalf("row failure of order %d, %v; want order 2", failed, err)
	}
}

// The orders that the detail check returned stay in the checkpoint, so that a
// later lease publishes them.
func TestSweepConfirmationKeepsReturnedOrdersOverALease(t *testing.T) {
	deferring := true
	sweep := newConfirmationSweep(t, 3, func(id int) (*olist.Response, error) {
		switch {
		case id == 1:
			return orderDetail(id), nil
		case id == 2 && deferring:
			return nil, &jobs.Deferral{}
		}
		return &olist.Response{Status: http.StatusNotFound}, nil
	})
	if sweep.lease() {
		t.Fatal("sweep completed while a check waits")
	}
	if confirm := sweep.checkpoint().Confirm; confirm == nil || confirm.After != 1 || !slices.Equal(confirm.Retained, []int64{1}) {
		t.Fatalf("saved check = %+v, want order 1 retained", confirm)
	}
	deferring = false
	if !sweep.lease() {
		t.Fatalf("sweep did not publish: %+v", sweep.checkpoint().Confirm)
	}
	assertListedOrders(t, sweep.pool, 1)
	assertOutageDeletes(t, sweep.pool, 2)
}

// No check starts after the time limit of the batch.
func TestSweepConfirmationStartsNoCheckAfterTheBatchTime(t *testing.T) {
	var sweep *orderSweep
	var starts []time.Duration
	var first time.Time
	sweep = newConfirmationSweep(t, 4, func(int) (*olist.Response, error) {
		if first.IsZero() {
			first = sweep.clock.Now()
		}
		starts = append(starts, sweep.clock.Now().Sub(first))
		sweep.clock.Add(40 * time.Second)
		return &olist.Response{Status: http.StatusNotFound}, nil
	})
	if sweep.lease() {
		t.Fatal("sweep completed in one batch")
	}
	if want := []time.Duration{0, 40 * time.Second}; !slices.Equal(starts, want) {
		t.Fatalf("checks started at %v, want %v", starts, want)
	}
	if confirm := sweep.checkpoint().Confirm; confirm == nil || confirm.After != 2 {
		t.Fatalf("saved check = %+v, want order 2 checked last", confirm)
	}
	if job := readOutageJob(t, sweep.pool, replicasync.JobKind(replica.Orders)); job.state != "pending" || job.attempts != 0 {
		t.Fatalf("job after the batch: %+v", job)
	}
}
