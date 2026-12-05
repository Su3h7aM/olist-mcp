//go:build integration

package integration

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// depositItems is a deposit list in the shape that the fake Olist serves.
const depositItems = `[{"id":8,"descricao":"Listed deposit"},{"id":9,"descricao":"Second deposit"}]`

// depositLive is the shape that GET /depositos answers live (keys only,
// 2026-11-29), with fictional values: an object with itens and no paginacao.
const depositLive = `{"itens":[
 {"id":8,"descricao":"Listed deposit","padrao":true,"desconsideraSaldo":false,"possuiReserva":true,"tipo":"P","conta":"Fictional company"},
 {"id":9,"descricao":"Second deposit","padrao":false,"desconsideraSaldo":true,"possuiReserva":false,"tipo":"V","conta":"Fictional company"}]}`

// startDeposit runs the deposit sync once in a new gateway and returns what the
// test needs to read its result.
func startDeposit(t *testing.T, body string, setup func(*env)) (e *env, company, kind string) {
	t.Helper()
	e, company = newEnv(t, nil), companies[0]
	if setup != nil {
		setup(e)
	}
	e.olist.reply("/depositos", body)
	g := e.start()
	g.authorize(company)
	kind = replicasync.JobKind(replica.SyncedResource("deposits"))
	if kind == "" {
		t.Fatal("the deposit resource is not registered")
	}
	if _, err := jobs.NewQueue(e.pool).Enqueue(t.Context(), jobs.Request{Kind: kind, AccountID: e.ids[company], IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	return e, company, kind
}

// TestDepositListShapes accepts both shapes that the contract leaves open for an
// unpaginated list: a bare array and a page object.
func TestDepositListShapes(t *testing.T) {
	const loaded = "Listed deposit,Second deposit"
	// The contract leaves both shapes open, and the live answer is the third.
	for name, body := range map[string]string{
		"array": depositItems,
		"page":  `{"itens":` + depositItems + `,"paginacao":{"limit":100,"offset":0,"total":2}}`,
		"live":  depositLive,
	} {
		t.Run(name, func(t *testing.T) {
			e, company, kind := startDeposit(t, body, nil)
			var names string
			for deadline := time.Now().Add(wait); names != loaded && time.Now().Before(deadline); {
				if err := e.pool.QueryRow(t.Context(), `SELECT string_agg(description,',' ORDER BY olist_id) FROM replica.deposits WHERE account_id=$1`,
					e.ids[company]).Scan(&names); err != nil {
					names = ""
				}
				time.Sleep(20 * time.Millisecond)
			}
			if names != loaded {
				var state, lastError string
				_ = e.pool.QueryRow(t.Context(), `SELECT state,last_error FROM jobs WHERE kind=$1 AND account_id=$2`, kind, e.ids[company]).
					Scan(&state, &lastError)
				t.Fatalf("the deposit list gave %q: job %s, %s", names, state, lastError)
			}
			line := waitSyncLog(t, e, "replica sync cycle completed")
			if line["resource"] != "deposits" || line["records"] != float64(2) || line["duration_ms"] == nil {
				t.Errorf("unexpected cycle log: %v", line)
			}
			if lines := e.logs.entries(t, "replica sync cycle completed"); len(lines) != 1 {
				t.Errorf("cycle completion logs = %d, want 1", len(lines))
			}
			if failures := e.logs.entries(t, "replica sync job failed"); len(failures) != 0 {
				t.Fatalf("a deposit sync of a valid shape logged a failure: %v", failures)
			}
		})
	}
}

// TestFailedSyncJobIsLogged reports a shape problem in one log line, with the
// job, the account and the stage, and never with a value of the response.
func TestFailedSyncJobIsLogged(t *testing.T) {
	e, company, kind := startDeposit(t, `{"conta":"`+privateData+`","`+privateData+`":"fictional"}`, nil)
	line := waitSyncLog(t, e, "replica sync job failed")
	if line["kind"] != kind || line["account_id"] != e.ids[company] || line["resource"] != "deposits" ||
		line["stage"] != "list" || line["operation_id"] != "ListarDepositosAction" ||
		line["attempt"] != float64(1) || line["offset"] != float64(0) || line["http_status"] != float64(200) {
		t.Errorf("the log line does not name the job, the account and the stage: %v", line)
	}
	assertSyncCallFields(t, line, 1, 0, 0)
	text, _ := line["error"].(string)
	for _, want := range []string{"deposits list: expected array or page", "got object with keys [conta]"} {
		if !strings.Contains(text, want) {
			t.Errorf("the log line says %q, not %q", text, want)
		}
	}
	resource := replica.SyncedResource("deposits")
	spec, _ := replica.ResourceByName(resource.Name)
	_, decodeErr := spec.DecodePage([]byte(`{"conta":"`+privateData+`"}`), 100, 0)
	wantReason := telemetry.CauseText(decodeErr)
	var coverageError, jobError string
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		err := e.pool.QueryRow(t.Context(), `SELECT c.last_error, j.last_error
 FROM replica_coverage c JOIN jobs j ON j.account_id=c.account_id AND j.kind=$3
 WHERE c.account_id=$1 AND c.resource=$2`, e.ids[company], resource.Name, kind).Scan(&coverageError, &jobError)
		if err == nil && jobError != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if wantReason == "" || coverageError != wantReason || jobError != wantReason {
		t.Errorf("failure descriptions: coverage %q, job %q, want %q", coverageError, jobError, wantReason)
	}
	e.assertNoSecretsIn("the log", e.logs.String())
}

func TestSyncFailureClearsBeforeCycleEnds(t *testing.T) {
	e, company := newEnv(t, nil), companies[0]
	// Two details fail and two stay pending behind them, so the cycle is still
	// incomplete at every check.
	e.olist.reply("/contatos", `{"itens":[{"id":1},{"id":2},{"id":3},{"id":4}],"paginacao":{"limit":100,"offset":0,"total":4}}`)
	for id := 1; id <= 4; id++ {
		e.olist.reply(fmt.Sprintf("/contatos/%d", id), fmt.Sprintf(`{"id":%d,"nome":"Contact"}`, id))
	}
	list, releaseList := context.WithCancel(t.Context())
	defer releaseList()
	failed, releaseFailed := context.WithCancel(t.Context())
	defer releaseFailed()
	retry, releaseRetry := context.WithCancel(t.Context())
	defer releaseRetry()
	next, releaseNext := context.WithCancel(t.Context())
	defer releaseNext()
	e.olist.script(company, fault{hang: true, release: list.Done()},
		fault{hang: true, release: failed.Done(), status: http.StatusBadRequest},
		fault{hang: true, release: retry.Done()}, fault{hang: true, release: next.Done(), status: http.StatusBadRequest})
	g := e.start()
	g.authorize(company)
	account, resource := e.ids[company], replica.Contacts.Name
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO replica_coverage (account_id,resource,last_error) VALUES ($1,$2,$3)`,
		account, resource, replica.CoverageAuthorizationRequired); err != nil {
		t.Fatal(err)
	}
	kind := replicasync.JobKind(replica.Contacts)
	if _, err := jobs.NewQueue(e.pool).Enqueue(t.Context(), jobs.Request{Kind: kind, AccountID: account, IdempotencyKey: kind}); err != nil {
		t.Fatal(err)
	}
	waitForCall := func() string {
		t.Helper()
		call := await(t, e.olist.arrived)
		if call.company != company {
			t.Fatalf("unexpected sync request for %q", call.company)
		}
		return call.path
	}
	checkCoverage := func(want string) {
		t.Helper()
		var got string
		var incomplete bool
		// A full pass needs the list and its details. The list sets list_observed_at
		// at completion while its details still load, so a finished list with
		// pending details is still an incomplete cycle.
		err := e.pool.QueryRow(t.Context(), `SELECT COALESCE(last_error,''), NOT initial_load_done AND (list_observed_at IS NULL OR EXISTS
 (SELECT 1 FROM replica.contacts WHERE account_id=$1 AND deleted_at IS NULL AND missed_scans=0 AND detail_pending))
 FROM replica_coverage WHERE account_id=$1 AND resource=$2`, account, resource).Scan(&got, &incomplete)
		if err != nil || got != want || !incomplete {
			t.Fatalf("coverage error = %q, want %q; cycle incomplete = %t; query error = %v", got, want, incomplete, err)
		}
	}
	if path := waitForCall(); path != "/contatos" {
		t.Fatalf("first request = %q, want contact list", path)
	}
	checkCoverage(replica.CoverageAuthorizationRequired)
	releaseList()
	first := waitForCall()
	if !strings.HasPrefix(first, "/contatos/") {
		t.Fatalf("second request = %q, want contact detail", first)
	}
	checkCoverage("")
	releaseFailed()
	// The failed row waits in backoff, so the job goes on with another row.
	second := waitForCall()
	if second == first {
		t.Fatalf("the job did not advance past %q", first)
	}
	line := waitSyncLog(t, e, "replica sync job failed")
	const reason = "unexpected Olist response status"
	if text, _ := line["error"].(string); !strings.Contains(text, reason) || line["stage"] != "detail" || line["http_status"] != float64(http.StatusBadRequest) {
		t.Fatalf("first failure did not report the detail response: %v", line)
	}
	if _, present := line["record_id"]; present {
		t.Error("detail failure log contains a record ID")
	}
	checkCoverage(reason)
	releaseRetry()
	if third := waitForCall(); third == first || third == second {
		t.Fatalf("third detail request = %q, want a row that was not read", third)
	}
	checkCoverage("")
	// A later failure must restore the error before the next request starts.
	hold, releaseHold := context.WithCancel(t.Context())
	defer releaseHold()
	e.olist.script(company, fault{hang: true, release: hold.Done()})
	releaseNext()
	waitForCall()
	checkCoverage(reason)
	e.assertNoSecretsIn("the log", e.logs.String())
}

func TestSyncDatabaseFailureIsLogged(t *testing.T) {
	e, company, kind := startDeposit(t, `[{"id":8,"descricao":"`+privateData+`"}]`, func(e *env) {
		if _, err := e.pool.Exec(t.Context(), `CREATE FUNCTION reject_deposit() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN
  RAISE EXCEPTION 'fictional private database value %', NEW.list_item
   USING ERRCODE='23514', CONSTRAINT='deposit_check', COLUMN='list_item';
 END
 $$;
 CREATE TRIGGER reject_deposit BEFORE INSERT ON replica.deposits FOR EACH ROW EXECUTE FUNCTION reject_deposit()`); err != nil {
			t.Fatal(err)
		}
	})
	line := waitSyncLog(t, e, "replica sync job failed")
	for key, want := range map[string]any{
		"kind": kind, "resource": "deposits", "account_id": e.ids[company], "stage": "list", "attempt": float64(1),
		"operation_id": "ListarDepositosAction", "http_status": float64(200), "offset": float64(0), "sqlstate": "23514",
		"constraint": "deposit_check", "column": "list_item",
	} {
		if line[key] != want {
			t.Errorf("%s = %v, want %v", key, line[key], want)
		}
	}
	e.assertNoSecretsIn("the log", e.logs.String())
	if strings.Contains(e.logs.String(), "fictional private database value") {
		t.Error("database error text appeared in the log")
	}
}

func waitSyncLog(t *testing.T, e *env, message string) map[string]any {
	t.Helper()
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		if lines := e.logs.entries(t, message); len(lines) > 0 {
			return lines[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no log line for %q", message)
	return nil
}
