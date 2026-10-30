package replicasync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/replicaingest"
)

type childrenTestServer struct {
	testServer *httptest.Server
	mutex      sync.Mutex
	calls      []string
	paged      map[string][]string
	raw        map[string]string
	fail       map[string]int
	block      map[string]bool
}

func childrenNewTestServer() *childrenTestServer {
	state := &childrenTestServer{}
	state.testServer = httptest.NewServer(http.HandlerFunc(state.childrenServeHTTP))
	return state
}

func (state *childrenTestServer) childrenServeHTTP(writer http.ResponseWriter, request *http.Request) {
	path := request.URL.Path
	state.mutex.Lock()
	state.calls = append(state.calls, path)
	failed, hasFail := state.fail[path]
	blocked := state.block[path]
	rawBody, hasRaw := state.raw[path]
	items, hasPaged := state.paged[path]
	state.mutex.Unlock()
	if blocked {
		<-request.Context().Done()
		return
	}
	if hasFail {
		http.Error(writer, "children test failure", failed)
		return
	}
	if hasRaw {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(rawBody))
		return
	}
	if hasPaged {
		offset, limit := childrenTestPaging(request.URL.Query(), len(items))
		page := items[offset:]
		if len(page) > limit {
			page = page[:limit]
		}
		var builder strings.Builder
		builder.WriteString(`{"itens":[`)
		builder.WriteString(strings.Join(page, ","))
		builder.WriteString(`],"paginacao":{"limit":` + strconv.Itoa(limit) + `,"offset":` + strconv.Itoa(offset) + `,"total":` + strconv.Itoa(len(items)) + `}}`)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(builder.String()))
		return
	}
	http.NotFound(writer, request)
}

func childrenTestPaging(query url.Values, total int) (int, int) {
	offset := 0
	limit := total
	if parsed, err := strconv.Atoi(query.Get("offset")); err == nil {
		offset = parsed
	}
	if parsed, err := strconv.Atoi(query.Get("limit")); err == nil && parsed > 0 {
		limit = parsed
	}
	if offset > total {
		offset = total
	}
	if limit <= 0 {
		limit = total - offset
	}
	return offset, limit
}

func (state *childrenTestServer) childrenCallCount(path string) int {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	total := 0
	for _, call := range state.calls {
		if call == path {
			total++
		}
	}
	return total
}

func (state *childrenTestServer) childrenSetFail(path string, status int) {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	if state.fail == nil {
		state.fail = map[string]int{}
	}
	state.fail[path] = status
}

func (state *childrenTestServer) childrenClearFail(path string) {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	delete(state.fail, path)
}

func childrenEndpoint(testingValue *testing.T, name string) Endpoint {
	testingValue.Helper()
	for _, endpoint := range ChildrenEndpoints() {
		if endpoint.Name == name {
			return endpoint
		}
	}
	testingValue.Fatalf("child endpoint %s missing", name)
	return Endpoint{}
}

func childrenCostItem(price float64, day string) string {
	return `{"data":"` + day + `","precoCusto":` + strconv.FormatFloat(price, 'f', 2, 64) + `}`
}

func TestChildrenRunsOncePerParent(t *testing.T) {
	ctx := context.Background()
	server := childrenNewTestServer()
	server.paged = map[string][]string{
		"/produtos/101/custos": {childrenCostItem(10.5, "2023-01-01")},
		"/produtos/202/custos": {childrenCostItem(20.5, "2023-02-01")},
	}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	if _, err := database.ExecContext(ctx, "INSERT INTO accounts(id) VALUES('children-other')"); err != nil {
		t.Fatal(err)
	}
	for _, parent := range []struct {
		account string
		id      int
	}{
		{engineTestAccount, 101},
		{engineTestAccount, 202},
		{"children-other", 303},
	} {
		if _, err := database.ExecContext(ctx, "INSERT INTO products(account_id, id) VALUES(?, ?)", parent.account, parent.id); err != nil {
			t.Fatal(err)
		}
	}
	engine := engineTestEngine(t, database, server.testServer)
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "product_costs"), []int64{101, 202}); err != nil {
		t.Fatal(err)
	}
	if got := server.childrenCallCount("/produtos/101/custos"); got != 1 {
		t.Fatalf("parent 101 calls = %d, want 1", got)
	}
	if got := server.childrenCallCount("/produtos/202/custos"); got != 1 {
		t.Fatalf("parent 202 calls = %d, want 1", got)
	}
	if got := server.childrenCallCount("/produtos/303/custos"); got != 0 {
		t.Fatalf("other account calls = %d, want 0", got)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM product_cost_history WHERE account_id = ?`, engineTestAccount); got != 2 {
		t.Fatalf("cost rows = %d, want 2", got)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM product_cost_history WHERE account_id = 'children-other'`); got != 0 {
		t.Fatalf("other account cost rows = %d, want 0", got)
	}
	for _, name := range []string{"product_costs:101", "product_costs:202"} {
		state, _, _, _ := engineProgressState(t, database, name)
		if state != "done" {
			t.Fatalf("progress %s state = %s, want done", name, state)
		}
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM sync_progress WHERE account_id = ? AND endpoint = 'product_costs'`, engineTestAccount); got != 0 {
		t.Fatalf("template progress rows = %d, want 0", got)
	}
}

func TestChildrenRestartSkipsCompletedParent(t *testing.T) {
	ctx := context.Background()
	server := childrenNewTestServer()
	server.paged = map[string][]string{
		"/produtos/101/custos": {childrenCostItem(10.5, "2023-01-01")},
		"/produtos/202/custos": {childrenCostItem(20.5, "2023-02-01")},
	}
	server.childrenSetFail("/produtos/202/custos", http.StatusInternalServerError)
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	for _, id := range []int{101, 202} {
		if _, err := database.ExecContext(ctx, "INSERT INTO products(account_id, id) VALUES(?, ?)", engineTestAccount, id); err != nil {
			t.Fatal(err)
		}
	}
	engine := engineTestEngine(t, database, server.testServer)
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "product_costs"), []int64{101, 202}); err == nil {
		t.Fatal("first run err = nil, want the parent 202 failure")
	}
	state, _, _, _ := engineProgressState(t, database, "product_costs:101")
	if state != "done" {
		t.Fatalf("parent 101 state = %s, want done", state)
	}
	state, _, _, _ = engineProgressState(t, database, "product_costs:202")
	if state != "error" {
		t.Fatalf("parent 202 state = %s, want error", state)
	}
	server.childrenClearFail("/produtos/202/custos")
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "product_costs"), []int64{101, 202}); err != nil {
		t.Fatal(err)
	}
	if got := server.childrenCallCount("/produtos/101/custos"); got != 2 {
		t.Fatalf("parent 101 calls = %d, want 2 (refreshed on restart)", got)
	}
	if got := server.childrenCallCount("/produtos/202/custos"); got != 2 {
		t.Fatalf("parent 202 calls = %d, want 2 (retried on restart)", got)
	}
	for _, name := range []string{"product_costs:101", "product_costs:202"} {
		state, _, _, _ := engineProgressState(t, database, name)
		if state != "done" {
			t.Fatalf("progress %s state = %s, want done", name, state)
		}
	}
}

func TestChildrenNotFoundCountsAsDone(t *testing.T) {
	ctx := context.Background()
	server := childrenNewTestServer()
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	if _, err := database.ExecContext(ctx, "INSERT INTO products(account_id, id) VALUES(?, 101)", engineTestAccount); err != nil {
		t.Fatal(err)
	}
	engine := engineTestEngine(t, database, server.testServer)
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "product_costs"), []int64{101, 202}); err != nil {
		t.Fatal(err)
	}
	state, _, _, _ := engineProgressState(t, database, "product_costs:101")
	if state != "done" {
		t.Fatalf("progress state = %s, want done", state)
	}
	pages, _, _, _ := engineEventSums(t, database, "product_costs:101", "error")
	if pages != 0 {
		t.Fatalf("error events = %d, want 0", pages)
	}
}

func TestChildrenPageErrorSetsErrorForThatChildOnly(t *testing.T) {
	ctx := context.Background()
	server := childrenNewTestServer()
	server.paged = map[string][]string{
		"/produtos/101/custos": {childrenCostItem(10.5, "2023-01-01")},
		"/produtos/202/custos": {childrenCostItem(20.5, "2023-02-01")},
	}
	server.childrenSetFail("/produtos/202/custos", http.StatusInternalServerError)
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	for _, id := range []int{101, 202} {
		if _, err := database.ExecContext(ctx, "INSERT INTO products(account_id, id) VALUES(?, ?)", engineTestAccount, id); err != nil {
			t.Fatal(err)
		}
	}
	engine := engineTestEngine(t, database, server.testServer)
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "product_costs"), []int64{101, 202}); err == nil {
		t.Fatal("run err = nil, want the parent 202 failure")
	}
	state, _, _, _ := engineProgressState(t, database, "product_costs:101")
	if state != "done" {
		t.Fatalf("parent 101 state = %s, want done", state)
	}
	state, _, lastError, _ := engineProgressState(t, database, "product_costs:202")
	if state != "error" {
		t.Fatalf("parent 202 state = %s, want error", state)
	}
	if !strings.Contains(lastError, "500") {
		t.Fatalf("parent 202 last_error = %q, want it to mention HTTP 500", lastError)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM product_cost_history WHERE account_id = ? AND product_id = 101`, engineTestAccount); got != 1 {
		t.Fatalf("parent 101 cost rows = %d, want 1", got)
	}
}

func TestChildrenCancelReturnsPromptly(t *testing.T) {
	server := childrenNewTestServer()
	server.paged = map[string][]string{"/produtos/101/custos": {childrenCostItem(10.5, "2023-01-01")}}
	server.block = map[string]bool{"/produtos/101/custos": true}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	if _, err := database.ExecContext(context.Background(), "INSERT INTO products(account_id, id) VALUES(?, 101)", engineTestAccount); err != nil {
		t.Fatal(err)
	}
	engine := engineTestEngine(t, database, server.testServer)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := engine.RunChildPass(ctx, childrenEndpoint(t, "product_costs"), []int64{101, 202})
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("cancel took %v, want a prompt return", elapsed)
	}
	state, _, _, _ := engineProgressState(t, database, "product_costs:101")
	if state != "running" {
		t.Fatalf("progress state = %s, want running", state)
	}
}

func TestChildrenUnpagedWholeList(t *testing.T) {
	ctx := context.Background()
	server := childrenNewTestServer()
	server.raw = map[string]string{"/contas-pagar/11/marcadores": `[{"descricao":"vip"}]`}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	if _, err := database.ExecContext(ctx, "INSERT INTO payables(account_id, id) VALUES(?, 11)", engineTestAccount); err != nil {
		t.Fatal(err)
	}
	engine := engineTestEngine(t, database, server.testServer)
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "payable_markers"), []int64{11}); err != nil {
		t.Fatal(err)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM payable_markers WHERE account_id = ? AND payable_id = 11 AND descricao = 'vip'`, engineTestAccount); got != 1 {
		t.Fatalf("payable markers = %d, want 1", got)
	}
	state, _, _, _ := engineProgressState(t, database, "payable_markers:11")
	if state != "done" {
		t.Fatalf("progress state = %s, want done", state)
	}
}

func TestChildrenPerItemWriter(t *testing.T) {
	ctx := context.Background()
	server := childrenNewTestServer()
	server.paged = map[string][]string{"/crm/assuntos/7/acoes": {`{"id":1,"descricao":"call"}`, `{"id":2,"descricao":"visit"}`}}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	now := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	if _, err := replicaingest.WriteCRMCaseList(ctx, database, engineTestAccount, json.RawMessage(`{"id":7,"assunto":"case"}`), now); err != nil {
		t.Fatal(err)
	}
	engine := engineTestEngine(t, database, server.testServer)
	if err := engine.RunChildPass(ctx, childrenEndpoint(t, "crm_actions"), []int64{7}); err != nil {
		t.Fatal(err)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM crm_actions WHERE account_id = ? AND case_id = 7`, engineTestAccount); got != 2 {
		t.Fatalf("crm actions = %d, want 2", got)
	}
	state, _, _, _ := engineProgressState(t, database, "crm_actions:7")
	if state != "done" {
		t.Fatalf("progress state = %s, want done", state)
	}
}
