package replicasync

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/su3h7am/olist-mcp/internal/replicaingest"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestIncrementalPassFilterFailureAndResume(t *testing.T) {
	var filters, offsets []string
	fail := false
	detailCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/marcas/1" {
			detailCalls++
			if fail {
				http.Error(w, "failure", 500)
				return
			}
			_, _ = w.Write([]byte(`{"id":1,"descricao":"brand"}`))
			return
		}
		filters = append(filters, r.URL.Query().Get("dataAtualizacao"))
		offsets = append(offsets, r.URL.Query().Get("offset"))
		_, _ = w.Write([]byte(`{"itens":[{"id":1,"descricao":"brand"}]}`))
	}))
	defer server.Close()
	db := engineOpenTestDB(t)
	engine := engineTestEngine(t, db, server)
	endpoint := engineBrandEndpoint("brands-incremental", "100")
	endpoint.UpdatedFilter = "dataAtualizacao"
	endpoint.Detail = &Detail{PathTemplate: "/marcas/{id}", IDField: "id", Write: engineBrandWrite}
	ctx := context.Background()
	if err := engine.RunEndpoint(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	var watermark string
	if err := db.QueryRow(`SELECT watermark FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, endpoint.Name).Scan(&watermark); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := engine.RunEndpoint(ctx, endpoint); err == nil {
		t.Fatal("expected detail failure")
	}
	var after string
	if err := db.QueryRow(`SELECT watermark FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, endpoint.Name).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != watermark {
		t.Fatalf("watermark advanced: %q -> %q", watermark, after)
	}
	fail = false
	if err := engine.RunEndpoint(ctx, endpoint); err != nil {
		t.Fatal(err)
	}
	if len(filters) != 3 || filters[0] != "" || filters[1] != watermark || filters[2] != watermark {
		t.Fatalf("filters %v watermark %q", filters, watermark)
	}
	if offsets[2] != "0" || detailCalls != 3 {
		t.Fatalf("offsets %v detail calls %d", offsets, detailCalls)
	}
}

func TestImmutableEndpointOnlyFetchedOnce(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; _, _ = w.Write([]byte(`{"itens":[]}`)) }))
	defer server.Close()
	engine := engineTestEngine(t, engineOpenTestDB(t), server)
	endpoint := engineBrandEndpoint("immutable", "100")
	for i := 0; i < 2; i++ {
		if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
}
func TestIncrementalSkipsUnchangedDetail(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/contatos/1" {
			calls++
			_, _ = w.Write([]byte(`{"id":1}`))
			return
		}
		_, _ = w.Write([]byte(`{"itens":[{"id":1,"dataAtualizacao":"2026-01-02 12:00:00"}]}`))
	}))
	defer server.Close()
	db := engineOpenTestDB(t)
	if _, err := db.Exec(`INSERT INTO contacts(account_id,id,data_atualizacao) VALUES(?,1,?)`, engineTestAccount, "2026-01-02 12:00:00"); err != nil {
		t.Fatal(err)
	}
	engine := engineTestEngine(t, db, server)
	endpoint := engineBrandEndpoint("contacts", "100")
	endpoint.Path = "/contatos"
	endpoint.UpdatedFilter, endpoint.UpdatedField, endpoint.UpdatedColumn = "dataAtualizacao", "dataAtualizacao", "data_atualizacao"
	endpoint.Detail = &Detail{PathTemplate: "/contatos/{id}", IDField: "id", Write: engineBrandWrite}
	if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("detail calls = %d", calls)
	}
}
func TestIncrementalRejectionDoesNotAdvanceWatermark(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"itens":[{"id":1,"descricao":"brand"}]}`))
	}))
	defer server.Close()
	db := engineOpenTestDB(t)
	engine := engineTestEngine(t, db, server)
	endpoint := engineBrandEndpoint("reject", "100")
	endpoint.UpdatedFilter = "dataAtualizacao"
	if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	var before, after, state string
	if err := db.QueryRow(`SELECT watermark FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, endpoint.Name).Scan(&before); err != nil {
		t.Fatal(err)
	}
	endpoint.Write = func(context.Context, *sql.DB, string, json.RawMessage, time.Time) (replicaingest.Result, error) {
		return replicaingest.Result{}, errors.New("rejected")
	}
	if err := engine.RunEndpoint(context.Background(), endpoint); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT watermark,state FROM sync_progress WHERE account_id=? AND endpoint=?`, engineTestAccount, endpoint.Name).Scan(&after, &state); err != nil {
		t.Fatal(err)
	}
	if before != after || state != "done" {
		t.Fatalf("watermark %q -> %q state %q", before, after, state)
	}
}
