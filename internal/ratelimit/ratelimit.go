// Package ratelimit keeps one request budget for each Olist account. Olist
// counts requests per account and per minute, and all applications of the
// account share that limit (D0032, docs/olist-api.md "Request limits").
package ratelimit

import (
	"errors"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// OlistShortLimit caps the configured burst and concurrency (D0040).
const OlistShortLimit = 4

// Clock is the time source of the budgets. It must use the same time base as
// the context deadlines that callers give to Acquire.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time                         { return time.Now() }
func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Config is the budget that each account gets. All accounts get the same one.
type Config struct {
	// PerMinute is the ceiling of requests per minute. Response headers can
	// lower the rate of an account, but never raise it above this value.
	PerMinute int
	// Burst is the number of requests that can start with no pause between them.
	Burst int
	// MaxConcurrent is the number of requests that can be in flight.
	MaxConcurrent int
	// Reserve is the part of the Olist limit that stays free for the other
	// applications of the account.
	Reserve int
	// MaxBlock is the longest block that a response header can cause.
	MaxBlock time.Duration
	// Clock is the time source. Nil selects the system clock.
	Clock Clock
}

func (c Config) validate() error {
	switch {
	case c.PerMinute < 1:
		return errors.New("ratelimit: PerMinute must be at least 1")
	case c.Burst < 1:
		return errors.New("ratelimit: Burst must be at least 1")
	case c.MaxConcurrent < 1:
		return errors.New("ratelimit: MaxConcurrent must be at least 1")
	case c.Reserve < 0:
		return errors.New("ratelimit: Reserve must not be negative")
	case c.MaxBlock <= 0:
		return errors.New("ratelimit: MaxBlock must be positive")
	}
	return nil
}

// Registry holds the budgets of the accounts. It is safe for concurrent use.
type Registry struct {
	cfg Config

	mu      sync.Mutex
	budgets map[string]*Budget
}

// NewRegistry returns an empty registry, or an error if cfg is not valid.
func NewRegistry(cfg Config) (*Registry, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if cfg.Clock == nil {
		cfg.Clock = systemClock{}
	}
	return &Registry{cfg: cfg, budgets: make(map[string]*Budget)}, nil
}

// For returns the budget of one account and creates it on first use. A budget
// stays in the registry for the life of the registry, so call For only with the
// ID of a registered account.
func (r *Registry) For(accountID string) *Budget {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.budgets[accountID]
	if !ok {
		b = &Budget{
			cfg:     r.cfg,
			slots:   make(chan struct{}, r.cfg.MaxConcurrent),
			limiter: rate.NewLimiter(perMinute(r.cfg.PerMinute), r.cfg.Burst),
		}
		r.budgets[accountID] = b
	}
	return b
}

func perMinute(n int) rate.Limit {
	return rate.Limit(float64(n) / time.Minute.Seconds())
}
