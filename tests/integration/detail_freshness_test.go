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
	"github.com/Su3h7aM/olist-mcp/internal/storage"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestListAndDetailTypedParity(t *testing.T) {
	pool := newOrderReplicaPool(t)
	reader := replicasync.NewReadThrough(pool)
	ctx := t.Context()
	for _, test := range []struct {
		resource                             replica.Resource
		list, detail, typedColumns, expected string
	}{
		{replica.Orders, `{"id":7,"numeroPedido":123,"situacao":3,"origemPedido":1,"valor":"25.75","dataCriacao":"2026-11-01","ecommerce":{"numeroPedidoEcommerce":"X123"}}`,
			`{"id":7,"numeroPedido":123,"situacao":3,"origemPedido":1,"valorTotalPedido":25.75,"data":"2026-11-01","ecommerce":{"numeroPedidoEcommerce":"X123"}}`,
			"order_number,status,origin,total_amount,order_date,ecommerce_order_number", `[123, 3, 1, 25.75, "2026-11-01", "X123"]`},
		{replica.Receivables, `{"id":7,"situacao":"aberto","data":"2026-11-01","saldo":25.75,"numeroBanco":"0123"}`,
			`{"id":7,"situacao":"aberto","data":"2026-11-01","saldo":25.75,"numeroBanco":"0123"}`,
			"status,issue_date,balance_amount,bank_number", `["aberto", "2026-11-01", 25.75, "0123"]`},
		{replica.Payables, `{"id":7,"situacao":"aberto","data":"2026-11-01","saldo":25.75}`,
			`{"id":7,"situacao":"aberto","data":"2026-11-01","saldo":25.75}`,
			"status,issue_date,balance_amount", `["aberto", "2026-11-01", 25.75]`},
		{replica.Contacts, `{"id":7,"nome":"Example","codigo":"X123","situacao":"A","tipoPessoa":"F","email":"person@example.test","telefone":"1234567"}`,
			`{"id":7,"nome":"Example","codigo":"X123","situacao":"A","tipoPessoa":"F","email":"person@example.test","telefone":"1234567"}`,
			"name,code,status,person_type,email,phone", `["Example", "X123", "A", "F", "person@example.test", "1234567"]`},
		{replica.Products, `{"id":7,"descricao":"Example","sku":"X123","situacao":"A","tipo":"P","precos":{"preco":25.75}}`,
			`{"id":7,"descricao":"Example","sku":"X123","situacao":"A","tipo":"P","precos":{"preco":25.75}}`,
			"description,sku,status,type,price_amount", `["Example", "X123", "A", "P", 25.75]`},
	} {
		t.Run(test.resource.Name, func(t *testing.T) {
			spec, _ := replica.ResourceByName(test.resource.Name)
			record := func(account, operation string, id int64, body string) {
				t.Helper()
				revision, err := reader.Reserve(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := reader.Record(ctx, account, operation, id, revision, nil, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			list := fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":1}}`, test.list)
			record(firstReplicaAccount, spec.ListOperation, 0, list)
			record(secondReplicaAccount, spec.Detail.Operation, 7, test.detail)
			checked := func(account string, hasDetail bool) time.Time {
				t.Helper()
				var result string
				var at *time.Time
				if err := pool.QueryRow(ctx, "SELECT jsonb_build_array("+test.typedColumns+")::text,detail_checked_at FROM "+test.resource.Table()+" WHERE account_id=$1 AND olist_id=7", account).Scan(&result, &at); err != nil {
					t.Fatal(err)
				}
				if result != test.expected || (at != nil) != hasDetail {
					t.Fatalf("typed row = %s, detail checked at %v, want %s, detail present %t", result, at, test.expected, hasDetail)
				}
				if at != nil {
					return *at
				}
				return time.Time{}
			}
			checked(firstReplicaAccount, false)
			before := checked(secondReplicaAccount, true)
			record(secondReplicaAccount, spec.ListOperation, 0, list)
			if after := checked(secondReplicaAccount, true); !after.Equal(before) {
				t.Fatalf("list write changed detail timestamp from %v to %v", before, after)
			}
			record(secondReplicaAccount, spec.Detail.Operation, 7, test.detail)
			before = checked(secondReplicaAccount, true)
			pending := func(want bool) {
				t.Helper()
				var got bool
				err := pool.QueryRow(ctx, "SELECT detail_pending FROM "+test.resource.Table()+" WHERE account_id=$1 AND olist_id=7", secondReplicaAccount).Scan(&got)
				if err != nil || got != want {
					t.Fatalf("detail pending = %t, want %t: %v", got, want, err)
				}
			}
			record(secondReplicaAccount, spec.ListOperation, 0, list)
			pending(false)
			var changed map[string]json.RawMessage
			if err := json.Unmarshal([]byte(test.list), &changed); err != nil {
				t.Fatal(err)
			}
			delete(changed, "situacao")
			body, err := json.Marshal(changed)
			if err != nil {
				t.Fatal(err)
			}
			changedList := fmt.Sprintf(`{"itens":[%s],"paginacao":{"limit":100,"offset":0,"total":1}}`, body)
			record(secondReplicaAccount, spec.ListOperation, 0, changedList)
			pending(true)
			if after := checked(secondReplicaAccount, true); !after.Equal(before) {
				t.Fatalf("changed list advanced the detail timestamp from %v to %v", before, after)
			}
		})
	}
	// The list and the details have their own cache age even on the same row.
	// The mirror serves a detail for one list period of the resource.
	for _, test := range []struct {
		age    time.Duration
		served bool
	}{
		{age: replica.Orders.Cadence.List - time.Second, served: true},
		{age: replica.Orders.Cadence.List + time.Second},
	} {
		if _, err := pool.Exec(ctx, `UPDATE replica.orders SET detail_pending=false,detail_checked_at=statement_timestamp()-$2::interval,synced_at=statement_timestamp() WHERE account_id=$1 AND olist_id=7`, secondReplicaAccount, test.age); err != nil {
			t.Fatal(err)
		}
		body, err := query.NewOrders(pool).Read(ctx, secondReplicaAccount, replica.GetOrder, 7, nil)
		if err != nil || (body != nil) != test.served {
			t.Fatalf("order detail checked %s ago: body %s, want served %t: %v", test.age, body, test.served, err)
		}
	}
}

func TestPayablesListLagWith1551Records(t *testing.T) {
	const total, due = 1551, 25
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	spec, _ := replica.ResourceByName(replica.Payables.Name)
	kind := replicasync.JobKind(spec.Resource)
	queue := jobs.NewQueue(pool)
	now := time.Now()
	old := now.Add(-24 * time.Hour)
	if _, err := pool.Exec(ctx, `INSERT INTO replica.payables (account_id,olist_id,list_item,detail,revision,detail_checked_at)
 SELECT $1,n,jsonb_build_object('id',n),jsonb_build_object('id',n),0,
 statement_timestamp()-CASE WHEN n<=$3 THEN $4::interval ELSE interval '24 hours' END
 FROM generate_series(1,$2::int) n`, firstReplicaAccount, total, due, spec.Cadence.DetailRound+time.Hour); err != nil {
		t.Fatal(err)
	}
	id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: kind})
	if err != nil {
		t.Fatal(err)
	}
	checkpoint, err := json.Marshal(replicasync.Checkpoint{LastFull: old})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET checkpoint=$2 WHERE id=$1`, id, checkpoint); err != nil {
		t.Fatal(err)
	}
	var checks atomic.Int32
	handlers := replicasync.Handlers(pool, func(_ context.Context, _ string, req olist.Request) (*olist.Response, error) {
		if req.Path == "/contas-pagar" {
			params, err := url.ParseQuery(req.RawQuery)
			if err != nil {
				return nil, err
			}
			offset, err := strconv.Atoi(params.Get("offset"))
			if err != nil {
				return nil, err
			}
			items := make([]string, 0, replicasync.PageSize)
			for id := offset + 1; id <= min(offset+replicasync.PageSize, total); id++ {
				items = append(items, fmt.Sprintf(`{"id":%d}`, id))
			}
			return &olist.Response{Status: http.StatusOK, Body: fmt.Appendf(nil, `{"itens":[%s],"paginacao":{"limit":%d,"offset":%d,"total":%d}}`, strings.Join(items, ","), replicasync.PageSize, offset, total)}, nil
		}
		id, ok := strings.CutPrefix(req.Path, "/contas-pagar/")
		if !ok {
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		if strings.HasSuffix(id, "/recebimentos") {
			return &olist.Response{Status: http.StatusOK, Body: []byte(`[]`)}, nil
		}
		checks.Add(1)
		return &olist.Response{Status: http.StatusOK, Body: fmt.Appendf(nil, `{"id":%s}`, id)}, nil
	})
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	runner, err := jobs.NewRunner(queue, config, handlers)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	finished := make(chan error, 1)
	go func() { finished <- runner.Run(runCtx) }()
	t.Cleanup(func() {
		stop()
		if err := <-finished; err != nil {
			t.Error(err)
		}
	})
	store := storage.New(pool, nil)
	deadline, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	for deadline.Err() == nil {
		coverage, err := store.ReplicaCoverage(deadline)
		if err != nil {
			t.Fatal(err)
		}
		if len(coverage) == 1 && coverage[0].InitialLoadDone {
			row := coverage[0]
			if row.Resource != spec.Name || !row.ListReady || row.ListObservedAt == nil || row.Lag == nil || *row.Lag >= spec.Cadence.List || time.Since(*row.ListObservedAt) >= spec.Cadence.List {
				t.Fatalf("payable list coverage = %+v", row)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if deadline.Err() != nil {
		t.Fatal("payable sync did not finish one cycle")
	}
	counts, err := store.ReplicaCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(counts) != 1 || counts[0].Listed != total || counts[0].OldestDetailCheck == nil || time.Since(*counts[0].OldestDetailCheck) < 23*time.Hour {
		t.Fatalf("payable detail coverage = %+v", counts)
	}
	// The first list can finish while the detail job checks old rows.
	waitDetailDrained(t, ctx, pool, firstReplicaAccount, replica.Payables)
	if got := int(checks.Load()); got != due {
		t.Fatalf("checked %d details, want %d", got, due)
	}
}
