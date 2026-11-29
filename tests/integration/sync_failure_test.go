//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/jobs"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	replicasync "github.com/Su3h7aM/olist-mcp/internal/sync"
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
func startDeposit(t *testing.T, body string) (e *env, company, kind string) {
	t.Helper()
	e, company = newEnv(t, nil), companies[0]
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
			e, company, kind := startDeposit(t, body)
			var names string
			for deadline := time.Now().Add(wait); names != loaded && time.Now().Before(deadline); {
				if err := e.pool.QueryRow(t.Context(), `SELECT string_agg(name,',' ORDER BY olist_id) FROM replica.deposits WHERE account_id=$1`,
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
			if failures := e.logs.entries(t, "replica sync job failed"); len(failures) != 0 {
				t.Fatalf("a deposit sync of a valid shape logged a failure: %v", failures)
			}
		})
	}
}

// TestFailedSyncJobIsLogged reports a shape problem in one log line, with the
// job, the account and the stage, and never with a value of the response.
func TestFailedSyncJobIsLogged(t *testing.T) {
	e, company, kind := startDeposit(t, `{"conta":"`+privateData+`"}`)
	var line map[string]any
	for deadline := time.Now().Add(wait); line == nil && time.Now().Before(deadline); {
		if lines := e.logs.entries(t, "replica sync job failed"); len(lines) > 0 {
			line = lines[0]
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if line == nil {
		t.Fatal("the failed deposit sync wrote no log line")
	}
	if line["kind"] != kind || line["account_id"] != e.ids[company] || line["stage"] != "list" {
		t.Errorf("the log line does not name the job, the account and the stage: %v", line)
	}
	text, _ := line["error"].(string)
	for _, want := range []string{"deposits list: expected array or page", "got object with keys [conta]"} {
		if !strings.Contains(text, want) {
			t.Errorf("the log line says %q, not %q", text, want)
		}
	}
	resource := replica.SyncedResource("deposits")
	var lastError string
	if err := e.pool.QueryRow(t.Context(), `SELECT last_error FROM replica_coverage WHERE account_id=$1 AND resource=$2`,
		e.ids[company], resource.Name).Scan(&lastError); err != nil || lastError != resource.SyncFailure() {
		t.Errorf("the coverage row says %q: %v", lastError, err)
	}
	e.assertNoSecretsIn("the log", e.logs.String())
}
