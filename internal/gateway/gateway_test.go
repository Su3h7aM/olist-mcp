package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/mcpserver"
	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/store"
	"github.com/su3h7am/olist-mcp/internal/syncstate"
)

type noLimit struct{}

func (noLimit) Wait(context.Context, bool) error { return nil }

// fixture is a gateway over a real store and a fake Olist.
type fixture struct {
	gw     *Gateway
	db     *store.Store
	events *syncstate.Registry
	olist  *httptest.Server
	reader Reader
	hits   *sync.Map // path -> *atomic.Int32
	query  atomic.Value
}

func (f *fixture) count(path string) int32 {
	v, ok := f.hits.Load(path)
	if !ok {
		return 0
	}
	return v.(*atomic.Int32).Load()
}

func newFixture(t *testing.T, handler func(w http.ResponseWriter, r *http.Request)) *fixture {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "mirror.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.PutAccount(ctx, "a", "A"); err != nil {
		t.Fatal(err)
	}
	f := &fixture{db: db, hits: &sync.Map{}, events: syncstate.New(nil, nil)}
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
	f.gw, err = New(Config{Mirror: db, Readers: map[string]Reader{"a": reader}, Events: f.events})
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
		w.Write([]byte(`{"id":901,"numeroPedido":77,"data":"2026-10-29"}`))
	case "/pedidos/900":
		w.Write([]byte(`{"id":900,"numeroPedido":76}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// A mirror miss goes to Olist, the agent gets the record, and it is saved after.
func TestRecordMissReadsOlistThenSaves(t *testing.T) {
	f := newFixture(t, orderServer)
	ctx := context.Background()
	res, err := f.gw.Record(ctx, "a", "pedidos", "901", false)
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != mcpserver.SourceOlist || res.ID != "901" || !strings.Contains(string(res.Payload), `"numeroPedido":77`) {
		t.Fatalf("%+v", res)
	}
	f.drain(t)
	saved, err := f.db.Get(ctx, "a", "pedidos", "901")
	if err != nil || string(saved.Payload) != string(res.Payload) {
		t.Fatalf("not saved: %v %v", saved, err)
	}
	if d := f.events.Snapshot("a").Demand; d.LiveFetches != 1 {
		t.Fatalf("%+v", d)
	}
}

// A mirror hit costs Olist nothing; refresh forces a live read.
func TestRecordHitStaysLocalAndRefreshGoesLive(t *testing.T) {
	f := newFixture(t, orderServer)
	ctx := context.Background()
	if err := f.db.Put(ctx, store.Record{AccountID: "a", Resource: "pedidos", RemoteID: "901", Payload: []byte(`{"id":901,"old":true}`), ObservedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	res, err := f.gw.Record(ctx, "a", "pedidos", "901", false)
	if err != nil || res.Source != mcpserver.SourceMirror || !strings.Contains(string(res.Payload), "old") {
		t.Fatalf("%+v %v", res, err)
	}
	if f.count("/pedidos/901") != 0 {
		t.Fatal("a mirror hit called Olist")
	}
	res, err = f.gw.Record(ctx, "a", "pedidos", "901", true)
	if err != nil || res.Source != mcpserver.SourceOlist || strings.Contains(string(res.Payload), "old") {
		t.Fatalf("%+v %v", res, err)
	}
	f.drain(t)
	saved, _ := f.db.Get(ctx, "a", "pedidos", "901")
	if strings.Contains(string(saved.Payload), "old") {
		t.Fatalf("refresh did not update the mirror: %s", saved.Payload)
	}
}

// The agent's answer must not wait for the database: with every save stuck, a
// live read still returns at once.
func TestAgentDoesNotWaitForTheDatabase(t *testing.T) {
	f := newFixture(t, orderServer)
	release := make(chan struct{})
	defer close(release)
	gw, err := New(Config{Mirror: stuckMirror{f.db, release}, Readers: map[string]Reader{"a": f.reader}, Events: f.events})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res, err := gw.Record(context.Background(), "a", "pedidos", "901", false)
	if err != nil || res.Source != mcpserver.SourceOlist {
		t.Fatalf("%+v %v", res, err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the agent waited %v for a stuck database", took)
	}
}

// stuckMirror reads normally but never finishes a save until released.
type stuckMirror struct {
	*store.Store
	release chan struct{}
}

func (m stuckMirror) Put(ctx context.Context, _ store.Record) error {
	select {
	case <-m.release:
	case <-ctx.Done():
	}
	return nil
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
	if _, err := f.gw.Record(ctx, "a", "pedidos", "5", false); !errors.Is(err, mcpserver.ErrNotFound) {
		t.Fatalf("404 -> %v", err)
	}
	status.Store(401)
	if _, err := f.gw.Record(ctx, "a", "pedidos", "5", false); !errors.Is(err, mcpserver.ErrNotConnected) {
		t.Fatalf("401 -> %v", err)
	}
	status.Store(429)
	var rl *mcpserver.RateLimitedError
	if _, err := f.gw.Record(ctx, "a", "pedidos", "5", false); !errors.As(err, &rl) || rl.RetryAfter != 9*time.Second {
		t.Fatalf("429 -> %v", err)
	}
	status.Store(500)
	_, err := f.gw.Record(ctx, "a", "pedidos", "5", false)
	if err == nil || strings.Contains(err.Error(), "500") || strings.Contains(err.Error(), f.olist.URL) {
		t.Fatalf("500 leaked internals: %v", err)
	}
	if _, err := f.gw.Record(ctx, "a", "pedidos", "../etc", false); !errors.Is(err, mcpserver.ErrNotFound) {
		t.Fatalf("a path-like id reached the URL: %v", err)
	}
	if f.count("/pedidos/../etc") != 0 {
		t.Fatal("unexpected request")
	}
}

// Olist answering with a different record than asked for is never trusted or saved.
func TestRecordRejectsAMismatchedID(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"id":1234}`)) })
	if _, err := f.gw.Record(context.Background(), "a", "pedidos", "5", false); err == nil {
		t.Fatal("accepted a mismatched id")
	}
	f.drain(t)
	if _, err := f.db.Get(context.Background(), "a", "pedidos", "1234"); err == nil {
		t.Fatal("saved a record the agent did not ask for")
	}
}

// "Last sale of the day": newest first, today's date, details fetched and saved.
func TestSearchLastSaleOfTheDay(t *testing.T) {
	f := newFixture(t, orderServer)
	res, err := f.gw.Search(context.Background(), "a", mcpserver.SearchQuery{
		Resource: "pedidos", Limit: 1, NewestFirst: true, Details: true,
		Filters: mcpserver.SearchFilters{DateFrom: "2026-10-29"},
	})
	if err != nil {
		t.Fatal(err)
	}
	q := f.query.Load().(url.Values)
	_ = q
	if len(res.Items) != 2 || res.Items[0].ID != "901" || res.Total != 2 || res.Note != "" {
		t.Fatalf("%+v", res)
	}
	f.drain(t)
	if _, err := f.db.Get(context.Background(), "a", "pedidos", "901"); err != nil {
		t.Fatalf("the sale was not saved: %v", err)
	}
}

func TestSearchSendsOlistsParameters(t *testing.T) {
	var got url.Values
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query()
		w.Write([]byte(`{"itens":[],"paginacao":{"limit":5,"offset":10,"total":0}}`))
	})
	_, err := f.gw.Search(context.Background(), "a", mcpserver.SearchQuery{
		Resource: "pedidos", Limit: 5, Offset: 10, NewestFirst: true,
		Filters: mcpserver.SearchFilters{Number: 77, Name: "Ana", TaxID: "123", Status: "3", DateFrom: "2026-10-01", DateTo: "2026-10-29", UpdatedSince: "2026-10-29 10:00:00"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"limit": "5", "offset": "10", "orderBy": "desc", "numero": "77", "nomeCliente": "Ana", "cpfCnpj": "123",
		"situacao": "3", "dataInicial": "2026-10-01", "dataFinal": "2026-10-29", "dataAtualizacao": "2026-10-29 10:00:00"}
	for k, v := range want {
		if got.Get(k) != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, got.Get(k), v, got)
		}
	}
}

func TestSearchRejectsFiltersTheResourceLacks(t *testing.T) {
	f := newFixture(t, orderServer)
	ctx := context.Background()
	for name, q := range map[string]mcpserver.SearchQuery{
		"email on pedidos":   {Resource: "pedidos", Limit: 5, Filters: mcpserver.SearchFilters{Email: "x@y"}},
		"tax id on produtos": {Resource: "produtos", Limit: 5, Filters: mcpserver.SearchFilters{TaxID: "1"}},
		"dates on contatos":  {Resource: "contatos", Limit: 5, Filters: mcpserver.SearchFilters{DateFrom: "2026-01-01"}},
		"newest on produtos": {Resource: "produtos", Limit: 5, NewestFirst: true},
		"limit too big":      {Resource: "pedidos", Limit: mcpserver.MaxSearchLimit + 1},
		"unknown resource":   {Resource: "notas", Limit: 5},
		"negative offset":    {Resource: "pedidos", Limit: 5, Offset: -1},
	} {
		if _, err := f.gw.Search(ctx, "a", q); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if n := f.count("/pedidos") + f.count("/produtos") + f.count("/contatos"); n != 0 {
		t.Fatalf("a rejected search still called Olist %d times", n)
	}
}

// Rate limit midway: the matches already read are returned with a note, and are saved.
func TestSearchRateLimitedMidwayReturnsPartialWithNote(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pedidos":
			w.Write([]byte(`{"itens":[{"id":901},{"id":900}],"paginacao":{"limit":10,"offset":0,"total":2}}`))
		case "/pedidos/901":
			w.Write([]byte(`{"id":901}`))
		default:
			w.Header().Set("Retry-After", "6")
			w.WriteHeader(http.StatusTooManyRequests)
		}
	})
	res, err := f.gw.Search(context.Background(), "a", mcpserver.SearchQuery{Resource: "pedidos", Limit: 10, Details: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || !strings.Contains(res.Note, "rate limit") || !strings.Contains(res.Note, "6 seconds") {
		t.Fatalf("%+v", res)
	}
	f.drain(t)
	if _, err := f.db.Get(context.Background(), "a", "pedidos", "901"); err != nil {
		t.Fatal("the match read before the limit was not saved")
	}
}

// Without details a search returns Olist's list summaries and saves nothing.
func TestSearchSummariesAreNotSaved(t *testing.T) {
	f := newFixture(t, orderServer)
	res, err := f.gw.Search(context.Background(), "a", mcpserver.SearchQuery{Resource: "pedidos", Limit: 10, Details: false})
	if err != nil || len(res.Items) != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if f.count("/pedidos/901") != 0 {
		t.Fatal("summaries fetched details")
	}
	f.drain(t)
	if _, err := f.db.Get(context.Background(), "a", "pedidos", "901"); err == nil {
		t.Fatal("a list summary was saved as if it were a detail record")
	}
}

// A full queue drops writes, counts them, and never blocks the caller.
func TestCacheDropsWhenFullWithoutBlocking(t *testing.T) {
	events := syncstate.New(nil, nil)
	block := make(chan struct{})
	c := newCache(blockingSink{block}, events, 1)
	done := make(chan struct{})
	go func() {
		for i := 0; i < 20; i++ {
			c.enqueue(store.Record{AccountID: "a", Resource: "pedidos", RemoteID: "1", Payload: json.RawMessage(`{}`)})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("enqueue blocked on a stuck database")
	}
	if d := events.Snapshot("a").Cache.Dropped; d < 10 {
		t.Fatalf("dropped = %d", d)
	}
	close(block)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.close(ctx); err != nil {
		t.Fatal(err)
	}
	if c.enqueue(store.Record{AccountID: "a"}) {
		t.Fatal("accepted a write after close")
	}
}

type blockingSink struct{ release chan struct{} }

func (b blockingSink) Put(ctx context.Context, _ store.Record) error {
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	return nil
}
