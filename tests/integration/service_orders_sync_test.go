//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
)

func TestServiceOrderSync(t *testing.T) {
	pool := newOrderReplicaPool(t)
	ctx := t.Context()
	queue := jobs.NewQueue(pool)
	var omit atomic.Bool
	var details atomic.Int32
	var requestedStatuses sync.Map
	accountName := func(account string) string {
		if account == secondReplicaAccount {
			return "second"
		}
		return "first"
	}
	fetch := func(_ context.Context, account string, req olist.Request) (*olist.Response, error) {
		name := accountName(account)
		var body string
		switch req.Path {
		case "/ordem-servico":
			query, err := url.ParseQuery(req.RawQuery)
			if err != nil || query.Get("limit") != "100" {
				return nil, fmt.Errorf("invalid service order pagination: %q", req.RawQuery)
			}
			partition := query.Get("situacao")
			if partition == "" {
				return &olist.Response{Status: http.StatusBadRequest}, nil
			}
			requestedStatuses.Store(account+"/"+partition, true)
			if partition == "0" && query.Get("offset") == "100" {
				return &olist.Response{Status: http.StatusOK, Body: []byte(`{"itens":[],"paginacao":{"limit":100,"offset":100,"total":100}}`)}, nil
			}
			if query.Get("offset") != "0" {
				return nil, fmt.Errorf("invalid service order offset: %q", query.Get("offset"))
			}
			if (partition != "3" && partition != "6") || omit.Load() && account == firstReplicaAccount {
				body = `{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`
			} else {
				amount := "120.00"
				if partition == "6" {
					amount = "123.45"
				}
				body = fmt.Sprintf(`{"itens":[{"id":42,"situacao":6,"data":"2026-11-29","dataPrevista":"2026-12-01 09:30:00","valor":%s,"numeroOrdemServico":"OS-42","cliente":{"id":7,"nome":"Customer %s"},"marcadores":[{"descricao":"Listed"}]}],"paginacao":{"limit":100,"offset":0,"total":1}}`, amount, name)
			}
		case "/ordem-servico/42":
			if omit.Load() && account == firstReplicaAccount {
				return &olist.Response{Status: http.StatusNotFound}, nil
			}
			details.Add(1)
			body = fmt.Sprintf(`{"id":42,"situacao":3,"data":"2026-11-29","dataPrevista":"2026-12-01 09:30:00","totalServicos":"100.25","totalOrdemServico":"456.78","totalPecas":"2.5","numeroOrdemServico":"OS-42","equipamento":"Equipment","equipamentoSerie":"SN-42","descricaoProblema":"Problem","observacoes":"Notes","orcar":false,"orcado":true,"observacoesServico":"Service notes","observacoesInternas":"Internal notes","alqComissao":10.5,"vlrComissao":45,"idForma":99,"idContaContabil":88,"desconto":"5,25","idListaPreco":9,"idLocalPrestacao":"LOC-1","idDeposito":10,"dataConclusao":"2026-11-29","vendedor":{"id":8,"nome":"Seller %s","codigo":"C-8","tipoPessoa":"J"},"contato":{"id":7,"nome":"Customer %s"},"tecnico":"Technician","categoria":{"id":5,"descricao":"Category"},"formaRecebimento":{"id":6,"nome":"Receiving method"},"formaPagamento":null,"unlisted":{"live":true}}`, name, name)
		case "/ordem-servico/42/marcadores":
			body = `[{"descricao":"Reviewed"}]`
		case "/contatos/7":
			body = fmt.Sprintf(`{"id":7,"nome":"Customer %s","codigo":"C-7","cpfCnpj":"000","situacao":"A","tipoPessoa":"F","email":"customer@example.test","telefone":"000"}`, name)
		case "/contatos/8":
			return &olist.Response{Status: http.StatusForbidden}, nil
		case "/formas-recebimento/6":
			body = `{"id":6,"nome":"Receiving method","situacao":"A"}`
		case "/listas-precos/9":
			body = `{"id":9,"descricao":"Price list"}`
		case "/depositos/10":
			body = `{"id":10,"descricao":"Deposit"}`
		default:
			return nil, fmt.Errorf("unexpected path %q", req.Path)
		}
		return &olist.Response{Status: http.StatusOK, Body: []byte(body)}, nil
	}
	config := jobs.DefaultConfig()
	config.PollInterval = 5 * time.Millisecond
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	runner, err := jobs.NewRunner(queue, config, replicasync.HandlersWithLogger(pool, func(ctx context.Context, account string, request olist.Request) (*olist.Response, proxy.Report, error) {
		res, err := fetch(ctx, account, request)
		return res, proxy.Report{Attempts: 1, RateLimited: 1, BudgetWait: 250 * time.Millisecond}, err
	}, logger))
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan error, 1)
	go func() { stopped <- runner.Run(runCtx) }()
	stopRunner := sync.OnceFunc(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(stopRunner)

	var sequence int
	run := func(account string, after time.Time) time.Time {
		t.Helper()
		sequence++
		kind := replicasync.JobKind(replica.ServiceOrders)
		id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: fmt.Sprintf("%s-%s-%d", kind, account, sequence)})
		if err != nil {
			t.Fatal(err)
		}
		deadline, stop := context.WithTimeout(ctx, 5*time.Second)
		defer stop()
		for deadline.Err() == nil {
			var latest time.Time
			var total int64
			err := pool.QueryRow(deadline, `SELECT c.list_observed_at,(j.checkpoint->>'Total')::bigint FROM replica_coverage c
 JOIN jobs j ON j.account_id=c.account_id AND j.id=$4
 WHERE c.account_id=$1 AND c.resource=$2 AND c.initial_load_done AND c.last_error IS NULL AND c.list_observed_at>$3`, account, replica.ServiceOrders.Name, after, id).Scan(&latest, &total)
			if err == nil {
				want := int64(1)
				if omit.Load() && account == firstReplicaAccount {
					want = 0
				}
				if total != want {
					t.Fatalf("completed sweep reported %d distinct rows, want %d", total, want)
				}
				// The list finished; its detail job still drains. The rows
				// below come from the detail load and its related reads.
				waitDetailDrained(t, ctx, pool, account, replica.ServiceOrders)
				return latest
			}
			time.Sleep(10 * time.Millisecond)
		}
		var state, checkpoint, lastError string
		_ = pool.QueryRow(ctx, `SELECT j.state,j.checkpoint::text,COALESCE(c.last_error,'') FROM jobs j
 LEFT JOIN replica_coverage c ON c.account_id=j.account_id AND c.resource=$2 WHERE j.id=$1`, id, replica.ServiceOrders.Name).Scan(&state, &checkpoint, &lastError)
		t.Fatalf("service order sync did not finish: state %s, checkpoint %s, error %s", state, checkpoint, lastError)
		return time.Time{}
	}

	firstSync := run(firstReplicaAccount, time.Time{})
	// A service order in a status that the sweep skips never enters the replica.
	for _, lookup := range replica.CodeLookups() {
		if lookup.Table != "service_order_status_codes" {
			continue
		}
		for _, status := range lookup.Codes() {
			if _, ok := requestedStatuses.Load(fmt.Sprintf("%s/%s", firstReplicaAccount, status.Code)); !ok {
				t.Errorf("service order sweep did not request status %s", status.Code)
			}
		}
	}
	run(secondReplicaAccount, time.Time{})
	if got := details.Load(); got != 2 {
		t.Fatalf("service order detail calls = %d, want 2", got)
	}

	var sellerExists bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM replica.sellers WHERE olist_id=8)`).Scan(&sellerExists); err != nil || sellerExists {
		t.Fatalf("service order created a seller: %t, %v", sellerExists, err)
	}

	targets := map[string]map[string]string{
		"contacts":                   {"name": "text", "code": "text", "tax_id": "text", "status": "text", "person_type": "text", "email": "text", "phone": "text"},
		"revenue_expense_categories": {"description": "text"},
		"payment_forms":              {"name": "text"},
		"price_lists":                {"description": "text"},
		"deposits":                   {"description": "text"},
	}
	spec, _ := replica.ResourceByName(replica.ServiceOrders.Name)
	for _, relation := range spec.Relations {
		if err := replica.CheckRelations(ctx, pool, []replica.Relation{{
			SourceTable: replica.ServiceOrders.Name, SourceColumn: relation.Column,
			TargetTable: relation.Target.Name, TargetFields: targets[relation.Target.Name],
		}}); err != nil {
			t.Fatal(err)
		}
	}

	tx, err := replica.BeginRead(ctx, pool, []string{firstReplicaAccount, secondReplicaAccount})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT s.account_id::text,c.name,se.name,cat.description,rm.name,pl.description,d.description,
 s.status,s.date::text,s.expected_at::text,s.listed_amount::text,s.service_order_number,s.service_amount::text,s.total_amount::text,s.parts_amount::text,
 s.equipment,s.equipment_serial_number,s.problem_description,s.notes,s.quote,s.quoted,s.service_notes,s.internal_notes,
 s.commission_rate::text,s.commission_amount::text,s.detail->>'idForma',s.detail->>'idContaContabil',s.discount_amount::text,s.service_location_id,s.completion_date::text,s.technician,
 m.description,s.detail IS NOT NULL,s.detail_pending
 FROM replica.service_orders s
 JOIN replica.service_order_markers m ON (m.account_id,m.service_order_id)=(s.account_id,s.id) AND m.ordinal=0 AND m.deleted_at IS NULL
 JOIN replica.contacts c ON c.account_id=s.account_id AND c.id=s.contact_id
 JOIN replica.contacts se ON se.account_id=s.account_id AND se.id=s.seller_contact_id AND se.olist_id=8
 JOIN replica.revenue_expense_categories cat ON cat.account_id=s.account_id AND cat.id=s.revenue_expense_category_id
 JOIN replica.payment_forms rm ON rm.account_id=s.account_id AND rm.id=s.payment_form_id
 JOIN replica.price_lists pl ON pl.account_id=s.account_id AND pl.id=s.price_list_id
 JOIN replica.deposits d ON d.account_id=s.account_id AND d.id=s.deposit_id
 ORDER BY s.account_id`)
	if err != nil {
		t.Fatal(err)
	}
	type serviceOrderRow struct {
		Account, Contact, Seller, Category, Method, PriceList, Deposit                            string
		Status, Date, ExpectedDate, Amount, Number, ServiceTotal, OrderTotal, PartsTotal          string
		Equipment, Serial, Problem, Notes                                                         string
		Quote, Quoted                                                                             bool
		ServiceNotes, InternalNotes, CommissionRate, CommissionAmount, Form, Accounting, Discount string
		Location, Completed, Technician, Marker                                                   string
		Detail, Pending                                                                           bool
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[serviceOrderRow])
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("service order rows = %d, want 2", len(got))
	}
	for i, row := range got {
		name := []string{"first", "second"}[i]
		if row.Account == "" || row.Contact != "Customer "+name || row.Seller != "Seller "+name || row.Category != "Category" || row.Method != "Receiving method" || row.PriceList != "Price list" || row.Deposit != "Deposit" {
			t.Fatalf("service order references for %s: %+v", name, row)
		}
		if row.Status != "3" || row.Date != "2026-11-29" || row.ExpectedDate != "2026-12-01 12:30:00+00" || row.Amount != "123.45" || row.Number != "OS-42" || row.ServiceTotal != "100.25" || row.OrderTotal != "456.78" || row.PartsTotal != "2.5" {
			t.Fatalf("service order totals for %s: %+v", name, row)
		}
		if row.Equipment != "Equipment" || row.Serial != "SN-42" || row.Problem != "Problem" || row.Notes != "Notes" || row.Quote || !row.Quoted || row.ServiceNotes != "Service notes" || row.InternalNotes != "Internal notes" || row.CommissionRate != "10.5" || row.CommissionAmount != "45" || row.Form != "99" || row.Accounting != "88" || row.Discount != "5.25" || row.Location != "LOC-1" || row.Completed != "2026-11-29" || row.Technician != "Technician" || row.Marker != "Listed" || !row.Detail || row.Pending {
			t.Fatalf("service order detail for %s: %+v", name, row)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}

	markerResponse, err := fetch(ctx, firstReplicaAccount, olist.Request{Path: "/ordem-servico/42/marcadores"})
	if err != nil {
		t.Fatal(err)
	}
	readThrough := replicasync.NewReadThrough(pool)
	markerRevision, err := readThrough.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := readThrough.Record(ctx, firstReplicaAccount, replica.GetServiceOrderMarkers, 42, markerRevision, nil, markerResponse.Body); err != nil {
		t.Fatal(err)
	}
	var marker string
	if err := pool.QueryRow(ctx, `SELECT m.description FROM replica.service_order_markers m JOIN replica.service_orders s
 ON (m.account_id,m.service_order_id)=(s.account_id,s.id) WHERE s.account_id=$1 AND s.olist_id=42 AND m.ordinal=0 AND m.deleted_at IS NULL`, firstReplicaAccount).Scan(&marker); err != nil || marker != "Reviewed" {
		t.Fatalf("marker child route = %q, %v", marker, err)
	}

	_, err = pool.Exec(ctx, `UPDATE replica.service_orders SET contact_id=(SELECT id FROM replica.contacts WHERE account_id=$2 AND olist_id=7)
 WHERE account_id=$1 AND olist_id=42`, firstReplicaAccount, secondReplicaAccount)
	requireReplicaSQLState(t, err, "23503")

	omit.Store(true)
	for sweep := 1; sweep <= 2; sweep++ {
		firstSync = run(firstReplicaAccount, firstSync)
		var missed int
		var deleted, otherDeleted bool
		err := pool.QueryRow(ctx, `SELECT a.missed_scans,a.deleted_at IS NOT NULL,b.deleted_at IS NOT NULL
 FROM replica.service_orders a JOIN replica.service_orders b ON a.olist_id=b.olist_id
 WHERE a.account_id=$1 AND b.account_id=$2 AND a.olist_id=42`, firstReplicaAccount, secondReplicaAccount).Scan(&missed, &deleted, &otherDeleted)
		if err != nil || missed != sweep || deleted != (sweep == 2) || otherDeleted {
			t.Fatalf("sweep %d: missed %d, deleted %t, other deleted %t (%v)", sweep, missed, deleted, otherDeleted, err)
		}
	}

	kind := replicasync.JobKind(replica.ServiceOrders)
	id, err := queue.Enqueue(ctx, jobs.Request{Kind: kind, AccountID: firstReplicaAccount, IdempotencyKey: "restart", NextRun: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	// Resume a saved partition whose sweep cursor no longer exists.
	if _, err := pool.Exec(ctx, `UPDATE jobs SET next_run_at=clock_timestamp(), checkpoint=$2::jsonb WHERE id=$1`, id,
		`{"Stage":"list","Sweep":1,"Offset":102,"Total":-1,"Partition":{"Active":true,"Index":2,"Base":2,"Total":101},"Calls":{"Attempts":5,"RateLimited":2,"BudgetWait":1500000000}}`); err != nil {
		t.Fatal(err)
	}
	deadline, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	for {
		var stage string
		if err := pool.QueryRow(deadline, `SELECT checkpoint->>'Stage' FROM jobs WHERE id=$1`, id).Scan(&stage); err != nil {
			t.Fatal(err)
		}
		if stage == "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	stopRunner()
	var next time.Time
	var restartCount int
	if err := pool.QueryRow(ctx, `SELECT next_run_at, (checkpoint->>'Restarts')::int FROM jobs WHERE id=$1`, id).Scan(&next, &restartCount); err != nil {
		t.Fatal(err)
	}
	if remaining := time.Until(next); restartCount != 1 || remaining < 45*time.Second || remaining > time.Minute {
		t.Fatalf("restart count %d, next run in %v", restartCount, remaining)
	}
	var restarts int
	for line := range bytes.SplitSeq(logs.Bytes(), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var fields struct {
			Message   string  `json:"msg"`
			Level     string  `json:"level"`
			Resource  string  `json:"resource"`
			Stage     string  `json:"stage"`
			Error     string  `json:"error"`
			Offset    int64   `json:"offset"`
			Partition int     `json:"partition_index"`
			Calls     int     `json:"olist_calls"`
			Limited   int     `json:"olist_429s"`
			WaitMS    float64 `json:"rate_limit_wait_ms"`
		}
		if err := json.Unmarshal(line, &fields); err != nil {
			t.Fatal(err)
		}
		if fields.Message != "replica sync sweep restarted" {
			continue
		}
		restarts++
		if fields.Level != "WARN" || fields.Resource != replica.ServiceOrders.Name || fields.Stage != replicasync.StageList ||
			fields.Offset != 100 || fields.Partition != 2 || !strings.Contains(fields.Error, "list changed during sweep") ||
			fields.Calls != 6 || fields.Limited != 3 || fields.WaitMS != 1750 {
			t.Errorf("restart log fields: %+v", fields)
		}
	}
	if restarts != 1 {
		t.Fatalf("restart warnings = %d, want 1", restarts)
	}
}
