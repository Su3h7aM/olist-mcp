package syncer

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/su3h7am/olist-mcp/internal/olist"
	"github.com/su3h7am/olist-mcp/internal/store"
)

// TestChangedSinceSendsOlistsFilter pins the query parameter each list endpoint
// documents for "changed since", the Brazilian wall-clock format, and that a
// zero time asks for everything.
func TestChangedSinceSendsOlistsFilter(t *testing.T) {
	type run func(context.Context, Reader, Writer, string, ...Option) (Progress, error)
	cases := []struct {
		resource, param string
		run             run
	}{
		{"produtos", "dataAlteracao", Products},
		{"contatos", "dataAtualizacao", Contacts},
		{"pedidos", "dataAtualizacao", Orders},
	}
	// 15:30 UTC is 12:30 in São Paulo (UTC-3, no daylight saving since 2019).
	since := time.Date(2026, 10, 29, 15, 30, 5, 0, time.UTC)
	for _, tc := range cases {
		t.Run(tc.resource, func(t *testing.T) {
			var mu sync.Mutex
			var seen []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/"+tc.resource {
					mu.Lock()
					seen = append(seen, r.URL.Query().Get(tc.param))
					mu.Unlock()
					w.Write([]byte(`{"itens":[],"paginacao":{"limit":100,"offset":0,"total":0}}`))
					return
				}
				t.Errorf("unexpected %s", r.URL.Path)
				w.WriteHeader(404)
			}))
			defer srv.Close()
			api, err := olist.NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			for _, at := range []time.Time{since, {}} {
				if _, err := tc.run(ctx, api, db, "a", WithSince(at)); err != nil {
					t.Fatal(err)
				}
			}
			if len(seen) != 2 || seen[0] != "2026-10-29 12:30:05" || seen[1] != "" {
				t.Fatalf("%s values = %q, want the São Paulo time then none", tc.param, seen)
			}
		})
	}
}

// TestResumeSkipsRecordsAlreadyMirrored: finishing an interrupted backfill reads
// the list again but fetches detail only for what is missing, and without
// WithResume every record is fetched.
func TestResumeSkipsRecordsAlreadyMirrored(t *testing.T) {
	var mu sync.Mutex
	details := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/produtos":
			w.Write([]byte(`{"itens":[{"id":1},{"id":2}],"paginacao":{"limit":100,"offset":0,"total":2}}`))
		case "/produtos/1", "/produtos/2":
			mu.Lock()
			details[r.URL.Path]++
			mu.Unlock()
			w.Write([]byte(`{"id":` + r.URL.Path[len("/produtos/"):] + `}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	api, err := olist.NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.PutAccount(ctx, "a", "A"); err != nil {
		t.Fatal(err)
	}
	if err = db.Put(ctx, store.Record{AccountID: "a", Resource: "produtos", RemoteID: "1", Payload: []byte(`{"id":1,"old":true}`), ObservedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}

	if _, err = Products(ctx, api, db, "a", WithResume()); err != nil {
		t.Fatal(err)
	}
	if details["/produtos/1"] != 0 || details["/produtos/2"] != 1 {
		t.Fatalf("resume fetched %v, want only product 2", details)
	}
	kept, _ := db.Get(ctx, "a", "produtos", "1")
	if string(kept.Payload) != `{"id":1,"old":true}` {
		t.Fatalf("resume overwrote a stored record: %s", kept.Payload)
	}

	if _, err = Products(ctx, api, db, "a"); err != nil {
		t.Fatal(err)
	}
	if details["/produtos/1"] != 1 || details["/produtos/2"] != 2 {
		t.Fatalf("a plain pass fetched %v, want both again", details)
	}
}

// TestProgressIsReported: the dashboard and log show how far a pass has got,
// including the list total as soon as the first page is known.
func TestProgressIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/produtos":
			w.Write([]byte(`{"itens":[{"id":1},{"id":2}],"paginacao":{"limit":100,"offset":0,"total":2}}`))
		case "/produtos/1", "/produtos/2":
			w.Write([]byte(`{"id":` + r.URL.Path[len("/produtos/"):] + `}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	api, _ := olist.NewClient(srv.URL, func(context.Context) (string, error) { return "token", nil })
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.PutAccount(ctx, "a", "A"); err != nil {
		t.Fatal(err)
	}
	if err = db.Put(ctx, store.Record{AccountID: "a", Resource: "produtos", RemoteID: "1", Payload: []byte(`{"id":1}`), ObservedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var seen []Progress
	final, err := Products(ctx, api, db, "a", WithResume(), WithProgress(func(p Progress) { seen = append(seen, p) }))
	if err != nil {
		t.Fatal(err)
	}
	if final.Total != 2 || final.Records != 1 || final.Skipped != 1 || final.Pages != 1 {
		t.Fatalf("final %+v", final)
	}
	if len(seen) == 0 || seen[0].Total != 2 && seen[1].Total != 2 {
		t.Fatalf("total not reported while running: %+v", seen)
	}
	last := seen[len(seen)-1]
	if last != final {
		t.Fatalf("last report %+v != final %+v", last, final)
	}
}
