package sync

import (
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/Su3h7aM/olist-mcp/internal/telemetry"
)

type callTotals struct {
	Attempts, RateLimited int
	BudgetWait            time.Duration
}

func (c *callTotals) add(other callTotals) {
	c.Attempts += other.Attempts
	c.RateLimited += other.RateLimited
	c.BudgetWait += other.BudgetWait
}

func (c callTotals) fields() []slog.Attr {
	return []slog.Attr{
		slog.Int("olist_calls", c.Attempts),
		slog.Int("olist_429s", c.RateLimited),
		slog.Float64("rate_limit_wait_ms", float64(c.BudgetWait)/float64(time.Millisecond)),
	}
}

type jobCallError struct {
	error
	calls callTotals
}

func (e *jobCallError) Unwrap() error { return e.error }

// JobFailureFields reports the lease counters and the safe failure fields.
func JobFailureFields(err error) []slog.Attr {
	var calls callTotals
	if failed, ok := errors.AsType[*jobCallError](err); ok {
		calls = failed.calls
	}
	return append(calls.fields(), failureFields(err)...)
}

func failureFields(err error) []slog.Attr {
	return slices.DeleteFunc(telemetry.FailureFields(err), func(attr slog.Attr) bool { return attr.Key == "record_id" })
}
