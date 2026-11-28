package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/proxy"
	"github.com/Su3h7aM/olist-mcp/internal/ratelimit"
)

// Proxy holds the settings of the read proxy and of its upstream requests. The
// packages that use the values check their ranges.
type Proxy struct {
	// Budget is the request budget of each account (D0032).
	Budget ratelimit.Config
	// Retry bounds the retries of one caller request.
	Retry proxy.RetryPolicy
	// RequestTimeout limits one caller request, with all waits and attempts.
	RequestTimeout time.Duration
	// UpstreamTimeout limits one upstream attempt.
	UpstreamTimeout time.Duration
	// MaxResponseBytes limits the size of one upstream response body.
	MaxResponseBytes int64
}

// defaultProxy is conservative: the Olist limit of an account depends on its
// plan and is shared with other applications (docs/olist-api.md).
func defaultProxy() Proxy {
	return Proxy{
		Budget: ratelimit.Config{
			PerMinute:      30,
			WritePerMinute: 20,
			SyncPercent:    25,
			Burst:          3,
			MaxConcurrent:  2,
			Reserve:        10,
			MaxBlock:       2 * time.Minute,
		},
		Retry: proxy.RetryPolicy{
			Attempts:  3,
			BaseDelay: 500 * time.Millisecond,
			MaxDelay:  10 * time.Second,
		},
		RequestTimeout:   time.Minute,
		UpstreamTimeout:  20 * time.Second,
		MaxResponseBytes: 10 << 20,
	}
}

func loadProxy() (Proxy, error) {
	p := defaultProxy()
	err := errors.Join(
		override("GATEWAY_BUDGET_PER_MINUTE", &p.Budget.PerMinute, strconv.Atoi),
		override("GATEWAY_BUDGET_WRITE_PER_MINUTE", &p.Budget.WritePerMinute, strconv.Atoi),
		override("GATEWAY_BUDGET_SYNC_PERCENT", &p.Budget.SyncPercent, strconv.Atoi),
		override("GATEWAY_BUDGET_BURST", &p.Budget.Burst, parseShortLimit),
		override("GATEWAY_BUDGET_MAX_CONCURRENT", &p.Budget.MaxConcurrent, parseShortLimit),
		override("GATEWAY_BUDGET_RESERVE", &p.Budget.Reserve, strconv.Atoi),
		override("GATEWAY_BUDGET_MAX_BLOCK", &p.Budget.MaxBlock, time.ParseDuration),
		override("GATEWAY_RETRY_ATTEMPTS", &p.Retry.Attempts, strconv.Atoi),
		override("GATEWAY_RETRY_BASE_DELAY", &p.Retry.BaseDelay, time.ParseDuration),
		override("GATEWAY_RETRY_MAX_DELAY", &p.Retry.MaxDelay, time.ParseDuration),
		override("GATEWAY_REQUEST_TIMEOUT", &p.RequestTimeout, time.ParseDuration),
		override("GATEWAY_UPSTREAM_TIMEOUT", &p.UpstreamTimeout, time.ParseDuration),
		override("GATEWAY_UPSTREAM_MAX_RESPONSE_BYTES", &p.MaxResponseBytes, parseInt64),
	)
	return p, err
}

func parseShortLimit(raw string) (int, error) {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	if value > ratelimit.OlistShortLimit {
		return 0, fmt.Errorf("must be at most %d (Olist short limit, D0040)", ratelimit.OlistShortLimit)
	}
	return value, nil
}

func parseInt64(s string) (int64, error) { return strconv.ParseInt(s, 10, 64) }

// override replaces *target with the value of an environment variable, when the
// variable is set.
func override[T any](name string, target *T, parse func(string) (T, error)) error {
	raw := os.Getenv(name)
	if raw == "" {
		return nil
	}
	v, err := parse(raw)
	if err != nil {
		return fmt.Errorf("%s: invalid value: %w", name, err)
	}
	*target = v
	return nil
}
