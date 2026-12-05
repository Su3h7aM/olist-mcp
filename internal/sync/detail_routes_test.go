package sync

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/Su3h7aM/olist-mcp/internal/olist"
	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/replica"
)

func TestReadDetailTriesTheAlternateRoute(t *testing.T) {
	spec, ok := replica.ResourceByName(replica.PaymentForms.Name)
	if !ok {
		t.Fatal("no payment form resource")
	}
	const (
		primary   = "/formas-recebimento/9"
		alternate = "/formas-pagamento/9"
		found     = http.StatusOK
		missing   = http.StatusNotFound
		refused   = http.StatusForbidden
		failed    = http.StatusInternalServerError
	)
	for _, test := range []struct {
		first, second, status int
		operation             string
		absent                bool
	}{
		{found, 0, found, replica.GetReceivingForm, false},
		{missing, found, found, replica.GetPaymentForm, false},
		{refused, found, found, replica.GetPaymentForm, false},
		{missing, missing, missing, replica.GetPaymentForm, true},
		{missing, refused, missing, replica.GetReceivingForm, false},
		{refused, missing, missing, replica.GetPaymentForm, false},
		{refused, refused, refused, replica.GetPaymentForm, false},
		{missing, failed, failed, replica.GetPaymentForm, false},
		{failed, 0, failed, replica.GetReceivingForm, false},
	} {
		var paths []string
		s := &cycle{fetch: func(_ context.Context, _ string, req olist.Request) (*olist.Response, proxy.Report, error) {
			paths = append(paths, req.Path)
			status := test.first
			if req.Path == alternate {
				status = test.second
			}
			return &olist.Response{Status: status}, proxy.Report{}, nil
		}}
		got, err := s.readDetail(t.Context(), "account", spec, []int64{9})
		want := []string{primary}
		if test.second != 0 {
			want = append(want, alternate)
		}
		if err != nil || got.response.Status != test.status || got.operation != test.operation || got.absent != test.absent || !slices.Equal(paths, want) {
			t.Errorf("statuses %d and %d: status %d from %s, absent %t, paths %v: %v",
				test.first, test.second, got.response.Status, got.operation, got.absent, paths, err)
		}
	}
}
