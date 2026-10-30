package replicasync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPayableWindowsAndProgress(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		_, _ = w.Write([]byte(`{"itens":[]}`))
	}))
	defer server.Close()
	db := engineOpenTestDB(t)
	engine := engineTestEngine(t, db, server)
	ep := engineBrandEndpoint("payables-test", "100")
	ep.Mode = ModeWindow
	ep.WindowFrom = "emissionFrom"
	ep.WindowTo = "emissionTo"
	ep.DueFrom = "dueFrom"
	ep.DueTo = "dueTo"
	for i := 0; i < 2; i++ {
		if err := engine.RunEndpoint(context.Background(), ep); err != nil {
			t.Fatal(err)
		}
	}
	if len(queries) != 3 {
		t.Fatal(queries)
	}
	for i, key := range []string{"emissionFrom", "dueFrom"} {
		req, err := http.NewRequest("GET", "http://example/?"+queries[i+1], nil)
		if err != nil {
			t.Fatal(err)
		}
		if req.URL.Query().Get(key) == "" {
			t.Fatal(queries)
		}
	}
}
