package main

import (
	"context"
	"net/http"
	"time"
)

const trafficInterval = 4 * time.Second

// traffic calls the API of the demo Gateway until ctx ends, so that the live
// view has requests to show: allowed reads, a refused operation, a fixed
// filter that the caller tries to set, and a bad token.
func traffic(ctx context.Context, apiURL string, tokens map[string]string) {
	partner, agent := tokens["Collection partner"], tokens["Reporting agent"]
	calls := []struct{ path, token string }{
		{"/v1/info?contas=central", agent},
		{"/v1/pedidos?contas=central&limit=5", agent},
		{"/v1/pedidos?contas=central", partner},
		{"/v1/produtos?contas=central&limit=5", agent},
		{"/v1/contas-receber?contas=central&situacao=pago", partner},
		{"/v1/contatos?contas=central", agent},
		{"/v1/pedidos?contas=central", "olgw_demo-token-that-does-not-exist"},
	}
	client := &http.Client{Timeout: trafficInterval}
	ticker := time.NewTicker(trafficInterval)
	defer ticker.Stop()
	for i := 0; ; i++ {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		call := calls[i%len(calls)]
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL+call.path, nil)
		if err != nil {
			return
		}
		request.Header.Set("Authorization", "Bearer "+call.token)
		// A failed call is only a missing row of the demo log.
		if response, err := client.Do(request); err == nil {
			_ = response.Body.Close()
		}
	}
}
