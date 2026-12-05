package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/admin"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
	"github.com/Su3h7aM/olist-mcp/internal/storage"
)

func TestSyncMetrics(t *testing.T) {
	const privateText = "fake-private-text"
	f := newFixture(t)
	age := 90 * time.Second
	var failure error
	reads := 0
	f.metrics.Register(SyncMetrics(f.logger, func(context.Context, time.Time) ([]admin.AccountSync, error) {
		reads++
		return []admin.AccountSync{{
			Account: storage.AccountSummary{ID: "id-1", Slug: "empresa_01", Name: privateText},
			Resources: []admin.ResourceSync{
				{Resource: replica.Orders.Name, PendingAge: &age, Backoff: 3, Jobs: []admin.JobFailure{
					{Stage: admin.LoadList, Dead: true},
					{Stage: admin.LoadDetails, Error: privateText},
				}},
				{Resource: replica.Products.Name},
			},
		}}, failure
	}))

	scrape := func() []string {
		w := httptest.NewRecorder()
		f.metrics.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		body, _ := io.ReadAll(w.Body)
		if strings.Contains(string(body), privateText) {
			t.Error("the metrics hold private text")
		}
		return strings.Split(string(body), "\n")
	}
	lines := scrape()
	for _, want := range []string{
		"gateway_sync_scrape_success 1",
		`gateway_sync_oldest_pending_detail_seconds{account="empresa_01",resource="orders"} 90`,
		`gateway_sync_backoff_records{account="empresa_01",resource="orders"} 3`,
		`gateway_sync_backoff_records{account="empresa_01",resource="products"} 0`,
		`gateway_sync_job_dead{account="empresa_01",resource="orders",stage="list"} 1`,
		`gateway_sync_job_last_error{account="empresa_01",resource="orders",stage="detail"} 1`,
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("metrics miss %s:\n%s", want, strings.Join(lines, "\n"))
		}
	}
	text := strings.Join(lines, "\n")
	for _, absent := range []string{
		`gateway_sync_oldest_pending_detail_seconds{account="empresa_01",resource="products"}`,
		`gateway_sync_job_dead{account="empresa_01",resource="orders",stage="detail"}`,
		`stage="list",error=`,
	} {
		if strings.Contains(text, absent) {
			t.Errorf("metrics hold %s:\n%s", absent, text)
		}
	}

	_ = scrape()
	if reads != 1 {
		t.Errorf("status reads after two scrapes = %d, want 1", reads)
	}
	failure = errors.New(privateText)
	failedReads := 0
	failedCollector := SyncMetrics(f.logger, func(context.Context, time.Time) ([]admin.AccountSync, error) {
		failedReads++
		return nil, failure
	})
	f.metrics = newFixture(t).metrics
	f.metrics.Register(failedCollector)
	lines = scrape()
	if !slices.Contains(lines, "gateway_sync_scrape_success 0") || strings.Contains(strings.Join(lines, "\n"), "gateway_sync_backoff_records") {
		t.Errorf("metrics after a failure:\n%s", strings.Join(lines, "\n"))
	}
	_ = scrape()
	if failedReads != 2 {
		t.Errorf("failed status reads after two scrapes = %d, want 2", failedReads)
	}
	if strings.Contains(f.logs.String(), privateText) {
		t.Error("the log holds the error text")
	}
}
