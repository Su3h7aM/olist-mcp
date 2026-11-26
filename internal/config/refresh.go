package config

import (
	"errors"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/oauth"
	"github.com/Su3h7aM/olist-mcp/internal/retry"
)

// defaultRefresh fits the documented Olist lifetimes: 4 hours for the access
// token and 1 day for the refresh token (D0031).
func defaultRefresh() oauth.RefreshConfig {
	return oauth.RefreshConfig{
		AccessMargin:   5 * time.Minute,
		DeadlineMargin: 2 * time.Hour,
		Interval:       5 * time.Minute,
		Retry: retry.Policy{
			Attempts:  3,
			BaseDelay: 500 * time.Millisecond,
			MaxDelay:  5 * time.Second,
		},
	}
}

func loadRefresh() (oauth.RefreshConfig, error) {
	r := defaultRefresh()
	err := errors.Join(
		override("GATEWAY_REFRESH_ACCESS_MARGIN", &r.AccessMargin, time.ParseDuration),
		override("GATEWAY_REFRESH_DEADLINE_MARGIN", &r.DeadlineMargin, time.ParseDuration),
		override("GATEWAY_REFRESH_INTERVAL", &r.Interval, time.ParseDuration),
		override("GATEWAY_REFRESH_ATTEMPTS", &r.Retry.Attempts, strconv.Atoi),
		override("GATEWAY_REFRESH_BASE_DELAY", &r.Retry.BaseDelay, time.ParseDuration),
		override("GATEWAY_REFRESH_MAX_DELAY", &r.Retry.MaxDelay, time.ParseDuration),
	)
	if err != nil {
		return oauth.RefreshConfig{}, err
	}
	return r, r.Validate()
}
