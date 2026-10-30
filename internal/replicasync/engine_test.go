package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/olistauth"
	"github.com/su3h7am/olist-mcp/internal/ratelimit"
	"github.com/su3h7am/olist-mcp/internal/replica"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	_ "modernc.org/sqlite"
)

const engineTestAccount = "acc-test"

type engineTestCall struct {
	enginePath   string
	engineOffset string
	engineLimit  string
}

type engineTestServer struct {
	testServer     *httptest.Server
	mutex          sync.Mutex
	calls          []engineTestCall
	items          []string
	listsByPath    map[string][]string
	detailBodies   map[string]string
	failFromOffset int64
	failStatus     int
	blockList      bool
}

func engineBrandItem(identifier int) string {
	return fmt.Sprintf(`{"id":%d,"descricao":"brand-%d"}`, identifier, identifier)
}

func engineServeItems(items []string, offset int, limit int) string {
	if offset > len(items) {
		offset = len(items)
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	page := items[offset:end]
	var builder strings.Builder
	builder.WriteString(`{"itens":[`)
	for index, item := range page {
		if index > 0 {
			builder.WriteString(",")
		}
		builder.WriteString(item)
	}
	builder.WriteString(`],"paginacao":{"limit":`)
	builder.WriteString(strconv.Itoa(limit))
	builder.WriteString(`,"offset":`)
	builder.WriteString(strconv.Itoa(offset))
	builder.WriteString(`,"total":`)
	builder.WriteString(strconv.Itoa(len(items)))
	builder.WriteString(`}}`)
	return builder.String()
}

func engineNewTestServer() *engineTestServer {
	state := &engineTestServer{failFromOffset: -1, failStatus: http.StatusInternalServerError}
	state.testServer = httptest.NewServer(http.HandlerFunc(state.engineServeHTTP))
	return state
}

func (state *engineTestServer) engineServeHTTP(writer http.ResponseWriter, request *http.Request) {
	offsetText := request.URL.Query().Get("offset")
	limitText := request.URL.Query().Get("limit")
	state.mutex.Lock()
	state.calls = append(state.calls, engineTestCall{enginePath: request.URL.Path, engineOffset: offsetText, engineLimit: limitText})
	detail, hasDetail := state.detailBodies[request.URL.Path]
	items := state.items
	if state.listsByPath != nil {
		if perPath, ok := state.listsByPath[request.URL.Path]; ok {
			items = perPath
		}
	}
	failFrom := state.failFromOffset
	failStatus := state.failStatus
	block := state.blockList
	state.mutex.Unlock()
	if block {
		<-request.Context().Done()
		return
	}
	if hasDetail {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(detail))
		return
	}
	offset := 0
	limit := len(items)
	if parsed, err := strconv.Atoi(offsetText); err == nil {
		offset = parsed
	}
	if parsed, err := strconv.Atoi(limitText); err == nil && parsed > 0 {
		limit = parsed
	}
	if failFrom >= 0 && int64(offset) >= failFrom {
		http.Error(writer, "engine test failure", failStatus)
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	_, _ = writer.Write([]byte(engineServeItems(items, offset, limit)))
}

func (state *engineTestServer) engineOffsets() []string {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	var offsets []string
	for _, call := range state.calls {
		if _, isDetail := state.detailBodies[call.enginePath]; isDetail {
			continue
		}
		offsets = append(offsets, call.engineOffset)
	}
	return offsets
}

func (state *engineTestServer) enginePaths() []string {
	state.mutex.Lock()
	defer state.mutex.Unlock()
	var paths []string
	for _, call := range state.calls {
		paths = append(paths, call.enginePath)
	}
	return paths
}

func engineOpenTestDB(testingValue *testing.T) *sql.DB {
	testingValue.Helper()
	ctx := context.Background()
	database, err := sql.Open("sqlite", filepath.Join(testingValue.TempDir(), "replica.db"))
	if err != nil {
		testingValue.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	testingValue.Cleanup(func() { _ = database.Close() })
	if _, err := database.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		testingValue.Fatal(err)
	}
	if _, err := database.ExecContext(ctx, "CREATE TABLE accounts (id TEXT PRIMARY KEY)"); err != nil {
		testingValue.Fatal(err)
	}
	if err := replica.Apply(ctx, database); err != nil {
		testingValue.Fatal(err)
	}
	if _, err := database.ExecContext(ctx, "INSERT INTO accounts(id) VALUES(?)", engineTestAccount); err != nil {
		testingValue.Fatal(err)
	}
	return database
}

func engineTestReader(testingValue *testing.T, serverURL string) *olist.LimitedReader {
	testingValue.Helper()
	client, err := olist.NewClient(serverURL, func(context.Context) (string, error) { return "engine-test-token", nil })
	if err != nil {
		testingValue.Fatal(err)
	}
	limiter, err := ratelimit.New(100000, 60, 90)
	if err != nil {
		testingValue.Fatal(err)
	}
	reader, err := olist.NewLimitedReader(client, limiter, true)
	if err != nil {
		testingValue.Fatal(err)
	}
	return reader
}

func engineTestEngine(testingValue *testing.T, database *sql.DB, server *httptest.Server) *Engine {
	testingValue.Helper()
	fixedNow := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	engine, err := NewEngine(database, engineTestAccount, engineTestReader(testingValue, server.URL), func() time.Time { return fixedNow })
	if err != nil {
		testingValue.Fatal(err)
	}
	return engine
}

func engineBrandWrite(ctx context.Context, database *sql.DB, account string, item json.RawMessage, now time.Time) (replicaingest.Result, error) {
	return replicaingest.WriteBrandList(ctx, database, account, item, now)
}

func engineBrandEndpoint(name string, limit string) Endpoint {
	filter := url.Values{}
	if limit != "" {
		filter.Set("limit", limit)
	}
	return Endpoint{Name: name, Stage: 1, Path: "/marcas", Filter: filter, Paged: true, Items: "itens", Write: engineBrandWrite}
}

func engineCount(testingValue *testing.T, database *sql.DB, query string, args ...any) int {
	testingValue.Helper()
	var total int
	if err := database.QueryRowContext(context.Background(), query, args...).Scan(&total); err != nil {
		testingValue.Fatal(err)
	}
	return total
}

func engineProgressState(testingValue *testing.T, database *sql.DB, name string) (string, int64, string, string) {
	testingValue.Helper()
	var state string
	var rowsDone int64
	var lastError sql.NullString
	var nextAttempt sql.NullString
	err := database.QueryRowContext(context.Background(), `SELECT state, rows_done, last_error, next_attempt_at FROM sync_progress WHERE account_id = ? AND endpoint = ?`, engineTestAccount, name).Scan(&state, &rowsDone, &lastError, &nextAttempt)
	if err != nil {
		testingValue.Fatal(err)
	}
	return state, rowsDone, lastError.String, nextAttempt.String
}

func engineEventSums(testingValue *testing.T, database *sql.DB, name string, kind string) (int, int64, int64, int64) {
	testingValue.Helper()
	var pages int
	var fetched, written, rejected int64
	err := database.QueryRowContext(context.Background(), `SELECT COUNT(*), COALESCE(SUM(fetched),0), COALESCE(SUM(written),0), COALESCE(SUM(rejected),0) FROM sync_event WHERE account_id = ? AND endpoint = ? AND kind = ?`, engineTestAccount, name, kind).Scan(&pages, &fetched, &written, &rejected)
	if err != nil {
		testingValue.Fatal(err)
	}
	return pages, fetched, written, rejected
}

func TestEngineRunsAllPagesInOrder(t *testing.T) {
	ctx := context.Background()
	server := engineNewTestServer()
	server.items = []string{engineBrandItem(1), engineBrandItem(2), engineBrandItem(3), engineBrandItem(4), engineBrandItem(5)}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server.testServer)
	if err := engine.RunEndpoint(ctx, engineBrandEndpoint("engine-brands", "2")); err != nil {
		t.Fatal(err)
	}
	offsets := server.engineOffsets()
	wantOffsets := []string{"0", "2", "4"}
	if len(offsets) != len(wantOffsets) {
		t.Fatalf("offsets = %v, want %v", offsets, wantOffsets)
	}
	for index := range wantOffsets {
		if offsets[index] != wantOffsets[index] {
			t.Fatalf("offsets = %v, want %v", offsets, wantOffsets)
		}
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM brands WHERE account_id = ?`, engineTestAccount); got != 5 {
		t.Fatalf("brands = %d, want 5", got)
	}
	state, rowsDone, _, _ := engineProgressState(t, database, "engine-brands")
	if state != "done" || rowsDone != 5 {
		t.Fatalf("progress = (%s, %d), want (done, 5)", state, rowsDone)
	}
	pages, fetched, written, _ := engineEventSums(t, database, "engine-brands", "page")
	if pages != 3 || fetched != 5 || written != 5 {
		t.Fatalf("page events = (%d pages, %d fetched, %d written), want (3, 5, 5)", pages, fetched, written)
	}
}

func TestEngineResumesAfterInterruption(t *testing.T) {
	server := engineNewTestServer()
	server.items = []string{engineBrandItem(1), engineBrandItem(2), engineBrandItem(3), engineBrandItem(4), engineBrandItem(5)}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server.testServer)
	interruptible, cancel := context.WithCancel(context.Background())
	defer cancel()
	writes := 0
	endpoint := engineBrandEndpoint("engine-resume", "2")
	endpoint.Write = func(ctx context.Context, database *sql.DB, account string, item json.RawMessage, now time.Time) (replicaingest.Result, error) {
		outcome, err := replicaingest.WriteBrandList(ctx, database, account, item, now)
		if err == nil {
			writes++
			if writes == 2 {
				cancel()
			}
		}
		return outcome, err
	}
	if err := engine.RunEndpoint(interruptible, endpoint); !errors.Is(err, context.Canceled) {
		t.Fatalf("first run err = %v, want context.Canceled", err)
	}
	state, _, _, _ := engineProgressState(t, database, "engine-resume")
	if state != "running" {
		t.Fatalf("progress state = %s, want running", state)
	}
	if err := engine.RunEndpoint(context.Background(), engineBrandEndpoint("engine-resume", "2")); err != nil {
		t.Fatal(err)
	}
	offsets := server.engineOffsets()
	wantOffsets := []string{"0", "2", "4"}
	if len(offsets) != len(wantOffsets) {
		t.Fatalf("offsets = %v, want %v", offsets, wantOffsets)
	}
	for index := range wantOffsets {
		if offsets[index] != wantOffsets[index] {
			t.Fatalf("offsets = %v, want %v", offsets, wantOffsets)
		}
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM brands WHERE account_id = ?`, engineTestAccount); got != 5 {
		t.Fatalf("brands = %d, want 5", got)
	}
	state, rowsDone, _, _ := engineProgressState(t, database, "engine-resume")
	if state != "done" || rowsDone != 5 {
		t.Fatalf("progress = (%s, %d), want (done, 5)", state, rowsDone)
	}
}

func TestEngineRecordsItemRejection(t *testing.T) {
	ctx := context.Background()
	server := engineNewTestServer()
	server.items = []string{engineBrandItem(1), engineBrandItem(2), engineBrandItem(3)}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server.testServer)
	endpoint := engineBrandEndpoint("engine-reject", "10")
	endpoint.Write = func(ctx context.Context, database *sql.DB, account string, item json.RawMessage, now time.Time) (replicaingest.Result, error) {
		if strings.Contains(string(item), `"id":2`) {
			return replicaingest.Result{}, errors.New("engine test writer failure")
		}
		return replicaingest.WriteBrandList(ctx, database, account, item, now)
	}
	if err := engine.RunEndpoint(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM brands WHERE account_id = ?`, engineTestAccount); got != 2 {
		t.Fatalf("brands = %d, want 2", got)
	}
	_, _, _, rejected := engineEventSums(t, database, "engine-reject", "page")
	if rejected != 1 {
		t.Fatalf("rejected = %d, want 1", rejected)
	}
	state, rowsDone, _, _ := engineProgressState(t, database, "engine-reject")
	if state != "done" || rowsDone != 2 {
		t.Fatalf("progress = (%s, %d), want (done, 2)", state, rowsDone)
	}
}

func TestEngineSourceErrorSetsErrorState(t *testing.T) {
	ctx := context.Background()
	server := engineNewTestServer()
	server.items = []string{engineBrandItem(1), engineBrandItem(2), engineBrandItem(3), engineBrandItem(4), engineBrandItem(5)}
	server.failFromOffset = 2
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server.testServer)
	if err := engine.RunEndpoint(ctx, engineBrandEndpoint("engine-failing", "2")); err == nil {
		t.Fatal("expected a source error, got nil")
	}
	state, rowsDone, lastError, nextAttempt := engineProgressState(t, database, "engine-failing")
	if state != "error" {
		t.Fatalf("progress state = %s, want error", state)
	}
	if rowsDone != 2 {
		t.Fatalf("rows_done = %d, want 2", rowsDone)
	}
	if !strings.Contains(lastError, "500") {
		t.Fatalf("last_error = %q, want it to mention HTTP 500", lastError)
	}
	if nextAttempt == "" {
		t.Fatal("next_attempt_at is empty, want a backoff timestamp")
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM sync_event WHERE account_id = ? AND endpoint = ? AND kind = 'error'`, engineTestAccount, "engine-failing"); got < 1 {
		t.Fatalf("error events = %d, want at least 1", got)
	}
}

func TestEngineDetailWrites(t *testing.T) {
	ctx := context.Background()
	server := engineNewTestServer()
	server.items = []string{engineBrandItem(7), engineBrandItem(8)}
	server.detailBodies = map[string]string{
		"/widgets/7": `{"id":7,"nome":"group-7"}`,
		"/widgets/8": `{"id":8,"nome":"group-8"}`,
	}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server.testServer)
	endpoint := engineBrandEndpoint("engine-detail", "10")
	endpoint.Detail = &Detail{
		PathTemplate: "/widgets/{id}",
		IDField:      "id",
		Write: func(ctx context.Context, database *sql.DB, account string, item json.RawMessage, now time.Time) (replicaingest.Result, error) {
			if strings.Contains(string(item), `"id":8`) {
				return replicaingest.Result{}, errors.New("engine test detail failure")
			}
			return replicaingest.WriteTagGroupList(ctx, database, account, item, now)
		},
	}
	if err := engine.RunEndpoint(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	paths := server.enginePaths()
	seenDetail := map[string]bool{}
	for _, path := range paths {
		seenDetail[path] = true
	}
	if !seenDetail["/widgets/7"] || !seenDetail["/widgets/8"] {
		t.Fatalf("detail paths requested = %v, want /widgets/7 and /widgets/8", paths)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM brands WHERE account_id = ?`, engineTestAccount); got != 2 {
		t.Fatalf("brands = %d, want 2", got)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM tag_groups WHERE account_id = ? AND id = 7`, engineTestAccount); got != 1 {
		t.Fatalf("tag_groups id 7 = %d, want 1", got)
	}
	_, _, _, rejected := engineEventSums(t, database, "engine-detail", "page")
	if rejected != 1 {
		t.Fatalf("rejected = %d, want 1 for the failed detail write", rejected)
	}
}

func TestEngineCancelReturnsPromptly(t *testing.T) {
	server := engineNewTestServer()
	server.items = []string{engineBrandItem(1)}
	server.blockList = true
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server.testServer)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := engine.RunEndpoint(ctx, engineBrandEndpoint("engine-cancel", "10"))
	elapsed := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("cancel took %v, want a prompt return", elapsed)
	}
	state, _, _, _ := engineProgressState(t, database, "engine-cancel")
	if state != "running" {
		t.Fatalf("progress state = %s, want running", state)
	}
}

func TestEngineSingleWritesWholeBody(t *testing.T) {
	ctx := context.Background()
	server := engineNewTestServer()
	server.detailBodies = map[string]string{"/single": `{"id":9,"descricao":"single-brand"}`}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server.testServer)
	endpoint := Endpoint{Name: "engine-single", Stage: 0, Path: "/single", Single: true, Write: engineBrandWrite}
	if err := engine.RunEndpoint(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM brands WHERE account_id = ? AND id = 9`, engineTestAccount); got != 1 {
		t.Fatalf("brands id 9 = %d, want 1", got)
	}
	state, rowsDone, _, _ := engineProgressState(t, database, "engine-single")
	if state != "done" || rowsDone != 1 {
		t.Fatalf("progress = (%s, %d), want (done, 1)", state, rowsDone)
	}
	pages, fetched, written, _ := engineEventSums(t, database, "engine-single", "page")
	if pages != 1 || fetched != 1 || written != 1 {
		t.Fatalf("page events = (%d pages, %d fetched, %d written), want (1, 1, 1)", pages, fetched, written)
	}
}

func TestEngineRunsInStageOrder(t *testing.T) {
	ctx := context.Background()
	server := engineNewTestServer()
	server.items = []string{engineBrandItem(1)}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server.testServer)
	late := engineBrandEndpoint("b-name", "10")
	late.Stage = 1
	late.Path = "/ep-b"
	early := engineBrandEndpoint("a-name", "10")
	early.Stage = 1
	early.Path = "/ep-a"
	first := engineBrandEndpoint("z-name", "10")
	first.Stage = 0
	first.Path = "/ep-z"
	if err := engine.Run(ctx, []Endpoint{late, early, first}); err != nil {
		t.Fatal(err)
	}
	paths := server.enginePaths()
	wantPaths := []string{"/ep-z", "/ep-a", "/ep-b"}
	if len(paths) != len(wantPaths) {
		t.Fatalf("paths = %v, want %v", paths, wantPaths)
	}
	for index := range wantPaths {
		if paths[index] != wantPaths[index] {
			t.Fatalf("paths = %v, want %v", paths, wantPaths)
		}
	}
}

func TestEngineBareListAcceptsBareArray(t *testing.T) {
	ctx := context.Background()
	body := `[` + engineBrandItem(1) + `,` + engineBrandItem(2) + `]`
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(body))
	}))
	defer server.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server)
	endpoint := Endpoint{Name: "engine-bare-array", Stage: 0, Path: "/widgets", Write: engineBrandWrite}
	if err := engine.RunEndpoint(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM brands WHERE account_id = ?`, engineTestAccount); got != 2 {
		t.Fatalf("brands = %d, want 2", got)
	}
	state, rowsDone, _, _ := engineProgressState(t, database, "engine-bare-array")
	if state != "done" || rowsDone != 2 {
		t.Fatalf("progress = (%s, %d), want (done, 2)", state, rowsDone)
	}
}

func TestEngineBareListAcceptsItensEnvelope(t *testing.T) {
	ctx := context.Background()
	body := `{"itens":[` + engineBrandItem(1) + `,` + engineBrandItem(2) + `],"paginacao":{"limit":100,"offset":0,"total":2}}`
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(body))
	}))
	defer server.Close()
	database := engineOpenTestDB(t)
	engine := engineTestEngine(t, database, server)
	endpoint := Endpoint{Name: "engine-bare-envelope", Stage: 0, Path: "/widgets", Write: engineBrandWrite}
	if err := engine.RunEndpoint(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM brands WHERE account_id = ?`, engineTestAccount); got != 2 {
		t.Fatalf("brands = %d, want 2", got)
	}
	state, rowsDone, _, _ := engineProgressState(t, database, "engine-bare-envelope")
	if state != "done" || rowsDone != 2 {
		t.Fatalf("progress = (%s, %d), want (done, 2)", state, rowsDone)
	}
}

type engineErrorSource struct {
	failErr error
	calls   int
}

func (source *engineErrorSource) Get(ctx context.Context, path string, query url.Values) (json.RawMessage, error) {
	source.calls++
	return nil, source.failErr
}

func TestEngineReauthorizationRecordsErrorAndStops(t *testing.T) {
	ctx := context.Background()
	database := engineOpenTestDB(t)
	fixedNow := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	source := &engineErrorSource{failErr: olistauth.ErrReauthorization}
	engine, err := NewEngine(database, engineTestAccount, source, func() time.Time { return fixedNow })
	if err != nil {
		t.Fatal(err)
	}
	endpoint := engineBrandEndpoint("engine-reauth", "10")
	err = engine.RunEndpoint(ctx, endpoint)
	if !errors.Is(err, olistauth.ErrReauthorization) {
		t.Fatalf("err = %v, want the reauthorization sentinel", err)
	}
	if source.calls != 1 {
		t.Fatalf("source calls = %d, want 1", source.calls)
	}
	state, _, lastError, nextAttempt := engineProgressState(t, database, "engine-reauth")
	if state != "error" {
		t.Fatalf("progress state = %s, want error (never done)", state)
	}
	if !strings.Contains(lastError, "reauthorization") {
		t.Fatalf("last_error = %q, want the reauthorization text", lastError)
	}
	if nextAttempt == "" {
		t.Fatal("next_attempt_at is empty, want a backoff timestamp")
	}
}

func TestEngineStaleRunningResumesAfterDeath(t *testing.T) {
	server := engineNewTestServer()
	server.items = []string{engineBrandItem(1), engineBrandItem(2), engineBrandItem(3), engineBrandItem(4), engineBrandItem(5)}
	defer server.testServer.Close()
	database := engineOpenTestDB(t)
	oldEngine := engineTestEngine(t, database, server.testServer)
	interruptible, cancel := context.WithCancel(context.Background())
	defer cancel()
	writes := 0
	dying := engineBrandEndpoint("engine-stale", "2")
	dying.Write = func(ctx context.Context, database *sql.DB, account string, item json.RawMessage, now time.Time) (replicaingest.Result, error) {
		outcome, err := replicaingest.WriteBrandList(ctx, database, account, item, now)
		if err == nil {
			writes++
			if writes == 2 {
				cancel()
			}
		}
		return outcome, err
	}
	if err := oldEngine.RunEndpoint(interruptible, dying); !errors.Is(err, context.Canceled) {
		t.Fatalf("first run err = %v, want context.Canceled", err)
	}
	if state, _, _, _ := engineProgressState(t, database, "engine-stale"); state != "running" {
		t.Fatalf("progress state = %s, want the running row the dead pass left", state)
	}
	fetchedBefore := len(server.engineOffsets())
	newEngine := engineTestEngine(t, database, server.testServer)
	if err := newEngine.RunEndpoint(context.Background(), engineBrandEndpoint("engine-stale", "2")); err != nil {
		t.Fatal(err)
	}
	offsets := server.engineOffsets()
	wantOffsets := []string{"0", "2", "4"}
	if len(offsets) != len(wantOffsets) {
		t.Fatalf("offsets = %v, want %v", offsets, wantOffsets)
	}
	for index := range wantOffsets {
		if offsets[index] != wantOffsets[index] {
			t.Fatalf("offsets = %v, want %v", offsets, wantOffsets)
		}
	}
	if fetchedBefore != 1 {
		t.Fatalf("dead pass fetched %d pages, want 1", fetchedBefore)
	}
	if got := engineCount(t, database, `SELECT COUNT(*) FROM brands WHERE account_id = ?`, engineTestAccount); got != 5 {
		t.Fatalf("brands = %d, want 5", got)
	}
	state, rowsDone, _, _ := engineProgressState(t, database, "engine-stale")
	if state != "done" || rowsDone != 5 {
		t.Fatalf("progress = (%s, %d), want (done, 5)", state, rowsDone)
	}
}
