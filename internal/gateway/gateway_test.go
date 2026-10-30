package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/mcpserver"
	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/replica"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	"github.com/su3h7am/olist-mcp/internal/replicaread"
	_ "modernc.org/sqlite"
)

type noLimit struct{}

func (noLimit) Wait(context.Context, bool) error { return nil }

// saveAdapter is the production save path: one live detail fetch written
// through replicaingest.SaveOnDemand. It is a thin adapter, not a mock:
// every write hits the real database.
type saveAdapter struct{ database *sql.DB }

func (s saveAdapter) Save(ctx context.Context, account, resource, remoteID string, payload json.RawMessage, now time.Time) error {
	return replicaingest.SaveOnDemand(ctx, s.database, account, resource, remoteID, payload, now)
}

// fixture is a gateway over a real replica database and a fake Olist.
type fixture struct {
	gw       *Gateway
	database *sql.DB
	local    *replicaread.Reader
	olist    *httptest.Server
	reader   Reader
	hits     *sync.Map // path -> *atomic.Int32
	query    atomic.Value
}

func (f *fixture) count(path string) int32 {
	v, ok := f.hits.Load(path)
	if !ok {
		return 0
	}
	return v.(*atomic.Int32).Load()
}

func (f *fixture) stored(t *testing.T, ctx context.Context, resource, remoteID string) replicaread.Row {
	t.Helper()
	row, found, err := f.local.Record(ctx, "a", resource, remoteID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatalf("%s %s was not saved", resource, remoteID)
	}
	return row
}

func newFixture(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *fixture {
	t.Helper()
	ctx := context.Background()
	database, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "replica.db"))
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		t.Fatal(err)
	}
	if err := replica.Apply(ctx, database); err != nil {
		t.Fatal(err)
	}
	if _, err := database.ExecContext(ctx, "INSERT INTO accounts(id) VALUES('a')"); err != nil {
		t.Fatal(err)
	}
	local := replicaread.New(database, nil)
	f := &fixture{database: database, local: local, hits: &sync.Map{}}
	f.olist = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _ := f.hits.LoadOrStore(r.URL.Path, &atomic.Int32{})
		c.(*atomic.Int32).Add(1)
		f.query.Store(r.URL.Query())
		handler(w, r)
	}))
	t.Cleanup(f.olist.Close)
	client, err := olist.NewClient(f.olist.URL, func(context.Context) (string, error) { return "token", nil })
	if err != nil {
		t.Fatal(err)
	}
	reader, err := olist.NewLimitedReader(client, noLimit{}, true)
	if err != nil {
		t.Fatal(err)
	}
	f.reader = reader
	f.gw, err = New(Config{Reader: database, Writer: database, Readers: map[string]Reader{"a": reader}})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) drain(t *testing.T) {
	t.Helper()
	// Close waits for the queue, which is what shutdown does.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.gw.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func orderServer(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/pedidos":
		w.Write([]byte(`{"itens":[{"id":901,"numeroPedido":77},{"id":900,"numeroPedido":76}],"paginacao":{"limit":10,"offset":0,"total":2}}`))
	case "/pedidos/901":
		w.Write([]byte(`{"id":901,"numeroPedido":77,"situacao":1,"data":"2026-10-29"}`))
	case "/pedidos/900":
		w.Write([]byte(`{"id":900,"numeroPedido":76,"situacao":1}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// A mirror miss goes to Olist, the agent gets the record, and it is saved after.
func TestRecordMissReadsOlistThenSaves(t *testing.T) {
	f := newFixture(t, orderServer)
	ctx := context.Background()
	res, err := f.gw.Record(ctx, "a", "pedidos", "901")
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != mcpserver.SourceOlist || res.ID != "901" || !mustContain(t, res.Payload, `"numeroPedido":77`) {
		t.Fatalf("%+v", res)
	}
	f.drain(t)
	saved := f.stored(t, ctx, "pedidos", "901")
	if saved.Fields["numeroPedido"] != int64(77) {
		t.Fatalf("saved fields = %#v", saved.Fields)
	}
}

func mustContain(t *testing.T, raw json.RawMessage, want string) bool {
	t.Helper()
	text := string(raw)
	for pos := 0; pos+len(want) <= len(text); pos++ {
		if text[pos:pos+len(want)] == want {
			return true
		}
	}
	t.Fatalf("payload %s does not contain %s", text, want)
	return false
}

// A mirror hit costs Olist nothing.
func TestRecordHitStaysLocal(t *testing.T) {
	f := newFixture(t, orderServer)
	ctx := context.Background()
	stale := json.RawMessage(`{"id":901,"numeroPedido":70,"situacao":1}`)
	if err := replicaingest.SaveOnDemand(ctx, f.database, "a", "pedidos", "901", stale, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	res, err := f.gw.Record(ctx, "a", "pedidos", "901")
	if err != nil || res.Source != mcpserver.SourceReplica || !mustContain(t, res.Payload, `"numeroPedido":70`) {
		t.Fatalf("%+v %v", res, err)
	}
	if f.count("/pedidos/901") != 0 {
		t.Fatal("a mirror hit called Olist")
	}
}

func TestRecordErrorsAreAgentSafe(t *testing.T) {
	status := atomic.Int32{}
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch int(status.Load()) {
		case 429:
			w.Header().Set("Retry-After", "9")
		}
		w.WriteHeader(int(status.Load()))
	})
	ctx := context.Background()
	status.Store(404)
	if _, err := f.gw.Record(ctx, "a", "pedidos", "5"); !errors.Is(err, mcpserver.ErrNotFound) {
		t.Fatalf("404 -> %v", err)
	}
	status.Store(401)
	if _, err := f.gw.Record(ctx, "a", "pedidos", "5"); !errors.Is(err, mcpserver.ErrNotConnected) {
		t.Fatalf("401 -> %v", err)
	}
	status.Store(429)
	var rl *mcpserver.RateLimitedError
	if _, err := f.gw.Record(ctx, "a", "pedidos", "5"); !errors.As(err, &rl) || rl.RetryAfter != 9*time.Second {
		t.Fatalf("429 -> %v", err)
	}
	status.Store(500)
	_, err := f.gw.Record(ctx, "a", "pedidos", "5")
	if err == nil || mustLeak(t, err.Error(), "500", f.olist.URL) {
		t.Fatalf("500 leaked internals: %v", err)
	}
	if _, err := f.gw.Record(ctx, "a", "pedidos", "../etc"); !errors.Is(err, mcpserver.ErrNotFound) {
		t.Fatalf("a path-like id reached the URL: %v", err)
	}
	if f.count("/pedidos/../etc") != 0 {
		t.Fatal("unexpected request")
	}
}

func mustLeak(t *testing.T, text, secret, url string) bool {
	t.Helper()
	return containsText(text, secret) || containsText(text, url)
}

func containsText(text, want string) bool {
	for pos := 0; pos+len(want) <= len(text); pos++ {
		if text[pos:pos+len(want)] == want {
			return true
		}
	}
	return false
}

// Olist answering with a different record than asked for is never trusted or saved.
func TestRecordRejectsAMismatchedID(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"id":1234}`)) })
	if _, err := f.gw.Record(context.Background(), "a", "pedidos", "5"); err == nil {
		t.Fatal("accepted a mismatched id")
	}
	f.drain(t)
	if _, found, err := f.local.Record(context.Background(), "a", "pedidos", "1234", false); err != nil || found {
		t.Fatalf("saved a record the agent did not ask for: found=%v err=%v", found, err)
	}
}

// "Last sale of the day": newest first, today's date, details fetched and saved.
func TestInvoiceMissSavesSynchronously(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"id":77}`)) })
	result, err := f.gw.Record(context.Background(), "a", "notas", "77")
	if err != nil || result.ReplicaSaved == nil || !*result.ReplicaSaved {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if f.count("/notas/77") != 1 {
		t.Fatal("detail endpoint not called")
	}
	var count int
	if err := f.database.QueryRow("SELECT count(*) FROM invoices WHERE account_id = ? AND id = ?", "a", 77).Scan(&count); err != nil || count != 1 {
		t.Fatalf("count=%d err=%v", count, err)
	}
}

func TestSaveFailureReturnsLivePayload(t *testing.T) {
	f := newFixture(t, orderServer)
	route := f.gw.routes["pedidos"]
	route.Write = func(context.Context, *sql.DB, string, json.RawMessage, time.Time) (replicaingest.Result, error) {
		return replicaingest.Result{}, errors.New("secret")
	}
	f.gw.routes["pedidos"] = route
	result, err := f.gw.Record(context.Background(), "a", "pedidos", "901")
	if err != nil || result.ReplicaSaved == nil || *result.ReplicaSaved || result.ReplicaSaveError != "write_failed" || len(result.Payload) == 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}
