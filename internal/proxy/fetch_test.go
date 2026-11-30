package proxy

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

func TestFetchForSyncReportsRetriesAndBudgetWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHarness(
			reply{status: http.StatusTooManyRequests, headers: []string{"Retry-After", "0"}},
			reply{status: http.StatusBadRequest, headers: []string{"X-RateLimit-Remaining", "0", "Retry-After", "0"}},
			reply{status: http.StatusOK},
		)
		opts := h.complete(t)
		handler, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		const account = "fictional-account"
		opts.Budgets.For(account).Observe(ratelimit.LaneLive, http.StatusTooManyRequests, http.Header{"Retry-After": {"2"}})
		res, report, err := handler.FetchForSync(t.Context(), account, olist.Request{Path: "/pedidos"})
		if err != nil || res == nil || res.Status != http.StatusOK {
			t.Fatalf("sync response = %v, error = %v", res, err)
		}
		if report.Attempts != 3 || report.RateLimited != 1 || report.BudgetWait != 2*time.Second {
			t.Errorf("sync report = %+v, want 3 calls, one 429 and 2s queued", report)
		}
	})
}
