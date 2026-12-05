package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

// listTimeout limits the database reads of one collector in a scrape.
const listTimeout = 5 * time.Second

// AccountMetrics returns the metrics of the registered accounts at the time of
// a scrape: the connection state, and the counters of the request budget. list
// returns all accounts. budget returns the counters of one of them.
func AccountMetrics(
	logger *slog.Logger,
	list func(context.Context) ([]accounts.Account, error),
	budget func(accountID string) ratelimit.Stats,
) telemetry.Collector {
	return func(ctx context.Context) []telemetry.Family {
		ctx, cancel := context.WithTimeout(ctx, listTimeout)
		defer cancel()
		account := []string{"account"}
		success := telemetry.Family{Name: "gateway_account_scrape_success", Kind: telemetry.KindGauge,
			Help: "1 when the scrape could read the accounts, 0 when it could not."}
		state := telemetry.Family{Name: "gateway_account_state", Kind: telemetry.KindGauge, Labels: []string{"account", "state"},
			Help: "1 for the connection state that the account has, 0 for the other states."}
		limits := telemetry.Family{Name: "gateway_upstream_limit_responses_total", Kind: telemetry.KindCounter, Labels: account,
			Help: "Limit responses of Olist, such as status 429."}
		waits := telemetry.Family{Name: "gateway_budget_waits_total", Kind: telemetry.KindCounter, Labels: account,
			Help: "Upstream attempts that waited for the request budget."}
		waited := telemetry.Family{Name: "gateway_budget_wait_seconds_total", Kind: telemetry.KindCounter, Labels: account,
			Help: "Time that upstream attempts waited for the request budget."}

		registered, err := list(ctx)
		if err != nil {
			logger.Warn("account metrics are not available", "cause", telemetry.Describe(err))
			success.Samples = []telemetry.Sample{{Value: 0}}
			return []telemetry.Family{success}
		}
		success.Samples = []telemetry.Sample{{Value: 1}}
		for _, a := range registered {
			labels := []string{a.Slug}
			for _, s := range accounts.Statuses() {
				var current float64
				if a.Status == s {
					current = 1
				}
				state.Samples = append(state.Samples, telemetry.Sample{Values: []string{a.Slug, string(s)}, Value: current})
			}
			stats := budget(a.ID)
			limits.Samples = append(limits.Samples, telemetry.Sample{Values: labels, Value: float64(stats.LimitHits)})
			waits.Samples = append(waits.Samples, telemetry.Sample{Values: labels, Value: float64(stats.Waits)})
			waited.Samples = append(waited.Samples, telemetry.Sample{Values: labels, Value: stats.WaitTime.Seconds()})
		}
		return []telemetry.Family{success, state, limits, waits, waited}
	}
}
