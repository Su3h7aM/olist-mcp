package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/accounts"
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

const (
	defaultBudgetPercent   = 50
	defaultReadPercentEnv  = "GATEWAY_BUDGET_DEFAULT_READ_PERCENT"
	defaultWritePercentEnv = "GATEWAY_BUDGET_DEFAULT_WRITE_PERCENT"
	budgetBurstEnv         = "GATEWAY_BUDGET_BURST"
	budgetConcurrentEnv    = "GATEWAY_BUDGET_MAX_CONCURRENT"
	budgetBlockEnv         = "GATEWAY_BUDGET_MAX_BLOCK"
)

func defaultBudget() ratelimit.Config {
	return ratelimit.Config{
		DefaultReadPercent:  defaultBudgetPercent,
		DefaultWritePercent: defaultBudgetPercent,
		Burst:               3,
		MaxConcurrent:       2,
		MaxBlock:            2 * time.Minute,
	}
}

// defaultProxy is conservative: the Olist limit of an account depends on its
// plan and is shared with other applications (docs/olist-api.md).
func defaultProxy() Proxy {
	return Proxy{
		Budget: defaultBudget(),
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
	budget, budgetErr := loadBudget()
	p.Budget = budget
	err := errors.Join(
		budgetErr,
		override("GATEWAY_RETRY_ATTEMPTS", &p.Retry.Attempts, strconv.Atoi),
		override("GATEWAY_RETRY_BASE_DELAY", &p.Retry.BaseDelay, time.ParseDuration),
		override("GATEWAY_RETRY_MAX_DELAY", &p.Retry.MaxDelay, time.ParseDuration),
		override("GATEWAY_REQUEST_TIMEOUT", &p.RequestTimeout, time.ParseDuration),
		override("GATEWAY_UPSTREAM_TIMEOUT", &p.UpstreamTimeout, time.ParseDuration),
		override("GATEWAY_UPSTREAM_MAX_RESPONSE_BYTES", &p.MaxResponseBytes, parseInt64),
	)
	return p, err
}

func loadBudget() (ratelimit.Config, error) {
	for _, legacy := range []struct{ name, replacements string }{
		{"GATEWAY_BUDGET_PER_MINUTE", defaultReadPercentEnv},
		{"GATEWAY_BUDGET_WRITE_PER_MINUTE", defaultWritePercentEnv},
		{"GATEWAY_BUDGET_RESERVE", defaultReadPercentEnv + " and " + defaultWritePercentEnv},
	} {
		if _, ok := os.LookupEnv(legacy.name); ok {
			return ratelimit.Config{}, fmt.Errorf("%s was removed. Unset it and use %s to set the default share (1 to 100 percent)", legacy.name, legacy.replacements)
		}
	}
	budget := defaultBudget()
	err := errors.Join(
		override(defaultReadPercentEnv, &budget.DefaultReadPercent, parseBudgetPercent),
		override(defaultWritePercentEnv, &budget.DefaultWritePercent, parseBudgetPercent),
		override(budgetBurstEnv, &budget.Burst, parseShortLimit),
		override(budgetConcurrentEnv, &budget.MaxConcurrent, parseShortLimit),
		override(budgetBlockEnv, &budget.MaxBlock, time.ParseDuration),
	)
	return budget, err
}

// ReportBudget writes the non-secret budget settings without loading other configuration.
func ReportBudget(w io.Writer) error {
	budget, err := loadBudget()
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s=%d\n%s=%d\n%s=%d\n%s=%d\n%s=%s\n",
		defaultReadPercentEnv, budget.DefaultReadPercent, defaultWritePercentEnv, budget.DefaultWritePercent,
		budgetBurstEnv, budget.Burst, budgetConcurrentEnv, budget.MaxConcurrent, budgetBlockEnv, budget.MaxBlock)
	return err
}

func parseBudgetPercent(raw string) (int, error) {
	value, err := strconv.Atoi(raw)
	if err != nil || !accounts.ValidBudgetPercent(value) {
		return 0, errors.New("must be an integer between 1 and 100")
	}
	return value, nil
}

func parseShortLimit(raw string) (int, error) {
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	return value, ratelimit.ValidateCapacity(value)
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
