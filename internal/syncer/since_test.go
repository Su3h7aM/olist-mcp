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
	type run func(context.Context, Reader, Writer, string, time.Time) (Progress, error)
	cases := []struct {
		resource, param string
		run             run
	}{
		{"produtos", "dataAlteracao", ProductsChangedSince},
		{"contatos", "dataAtualizacao", ContactsChangedSince},
		{"pedidos", "dataAtualizacao", OrdersChangedSince},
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
				if _, err := tc.run(ctx, api, db, "a", at); err != nil {
					t.Fatal(err)
				}
			}
			if len(seen) != 2 || seen[0] != "2026-10-29 12:30:05" || seen[1] != "" {
				t.Fatalf("%s values = %q, want the São Paulo time then none", tc.param, seen)
			}
		})
	}
}
