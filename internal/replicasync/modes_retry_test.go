package replicasync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDimensionDetailFailureRetries(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/depositos" {
			_, _ = w.Write([]byte(`[{"id":1,"descricao":"one"}]`))
			return
		}
		calls++
		if calls == 1 {
			http.Error(w, "failure", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`{"id":1,"descricao":"one"}`))
	}))
	defer server.Close()
	engine := engineTestEngine(t, engineOpenTestDB(t), server)
	var ep Endpoint
	for _, candidate := range Stage0Endpoints() {
		if candidate.Name == "deposits" {
			ep = candidate
		}
	}
	if err := engine.RunDimension(context.Background(), ep); err == nil {
		t.Fatal("expected detail failure")
	}
	if err := engine.RunDimension(context.Background(), ep); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("detail calls %d", calls)
	}
}
